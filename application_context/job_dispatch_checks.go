package application_context

import (
	"context"
	"errors"
	"log"
	"sort"
	"sync"
	"time"

	"mahresources/auth"
	"mahresources/jobs"
	"mahresources/models"

	"gorm.io/gorm"
)

// A dispatch that re-checks the account its Job acts as can find that the check
// itself did not answer: the users or groups read failed. That is not a refusal,
// and blocking the Job on it made a passing outage into a Job only Resume could
// restart. The execution goes back to the queue instead, under its own token, with
// a row that says what it waits for, and this process's dispatch loop passes over
// it for a while before asking again: one second, doubling with each failure in a
// row, up to thirty (giveBackDeferral, the plugin-action admission's backoff).
//
// The deferral is this process's memory. Another process may claim the Job at once
// and ask its own database connection; a restart forgets the streak and asks again.

// jobDispatchChecksUnansweredReason is the queued event's reason for such a return.
const jobDispatchChecksUnansweredReason = "checks-unanswered"

// dispatchCheckForget is how long after its last deferral ran out a Job's streak is
// kept. A Job that has not come back by then ended or ran elsewhere, and its next
// failure starts again from one second.
const dispatchCheckForget = 2 * pluginActionGiveBackCap

type dispatchCheckDeferral struct {
	kind   string
	streak int
	until  time.Time
}

// dispatchCheckDeferrals is one process's record of the Jobs whose dispatch could
// not read the account they act as.
type dispatchCheckDeferrals struct {
	mu    sync.Mutex
	byJob map[string]dispatchCheckDeferral
}

func newDispatchCheckDeferrals() *dispatchCheckDeferrals {
	return &dispatchCheckDeferrals{byJob: make(map[string]dispatchCheckDeferral)}
}

// deferJob records one more failed check for a Job and answers how long it stays
// out of the claim loop.
func (d *dispatchCheckDeferrals) deferJob(jobID, kind string, now time.Time) time.Duration {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	entry := d.byJob[jobID]
	if !entry.until.IsZero() && now.Sub(entry.until) > dispatchCheckForget {
		entry.streak = 0
	}
	entry.kind = kind
	entry.streak++
	wait := giveBackDeferral(entry.streak)
	entry.until = now.Add(wait)
	d.byJob[jobID] = entry
	return wait
}

// answered forgets a Job whose checks answered, refusal or not.
func (d *dispatchCheckDeferrals) answered(jobID string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.byJob, jobID)
}

// passOver lists the Jobs of one Kind still inside their deferral, and forgets the
// ones whose streak has lapsed.
func (d *dispatchCheckDeferrals) passOver(kind string, now time.Time) []string {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var waiting []string
	for jobID, entry := range d.byJob {
		if now.Sub(entry.until) > dispatchCheckForget {
			delete(d.byJob, jobID)
			continue
		}
		if entry.kind == kind && now.Before(entry.until) {
			waiting = append(waiting, jobID)
		}
	}
	sort.Strings(waiting)
	return waiting
}

// errDispatchAccountDeleted is dispatchBinding's answer when the account a
// claimed execution acts as no longer exists.
var errDispatchAccountDeleted = errors.New("the account this job runs as was deleted")

// answerDispatchCheck settles a claimed execution whose account check did not
// clear it to run, by what the check found. An account that was deleted after the
// claim (the claim's own check saw it) can never run the work, so the Job ends
// failed as the claim would have ended it (jobs.PrincipalMissingFailure), never
// blocked with a Resume that could not help. A read that failed answered
// nothing: the execution goes back to the queue, and this process does not claim
// it again until its deferral runs out. A cancellation already recorded against
// the Job ends it instead (requeueDownloadExecution). A disabled or demoted
// account is an answer the caller blocks on; it does not reach here.
func (ctx *MahresourcesContext) answerDispatchCheck(execution jobs.Execution, readErr error) error {
	if errors.Is(readErr, errDispatchAccountDeleted) {
		ctx.dispatchChecksAnswered(execution.JobID)
		return ctx.finishQueueJob(execution, jobs.StateFailed, jobs.PrincipalMissingFailure(), nil)
	}
	wait := ctx.dispatchChecks.deferJob(execution.JobID, execution.Kind, time.Now())
	log.Printf("warning: the account Job %s acts as could not be checked (%v); it waits in the queue and is asked again in %s",
		execution.JobID, readErr, wait)
	return ctx.requeueDownloadExecution(execution, jobDispatchChecksUnansweredReason,
		downloadWaitingPhase, pluginActionWaitingForChecks)
}

// dispatchChecksAnswered records that a Job's dispatch could check its account.
func (ctx *MahresourcesContext) dispatchChecksAnswered(jobID string) {
	ctx.dispatchChecks.answered(jobID)
}

// dispatchBinding binds the account a claimed execution acts as, for the checks a
// dispatch makes and the work it then runs. It is the resolution
// principalForPluginActor makes (a disabled account binds deny-all, which is an
// answer), except in two ways, each settled by answerDispatchCheck: an account
// that no longer exists answers errDispatchAccountDeleted, and a read which failed
// (the account's, or the scope subtree's) is returned rather than bound as
// deny-all. Work the host runs as itself (no account) gets this context unchanged.
//
// The reads are bounded by dispatchCheckReadBound, so a stalled one ends as a
// failed read the caller defers, rather than holding the claim and its capacity
// for as long as it stalls. The binding it answers carries the scope and the
// acting user without that deadline: the work it runs is not bounded by it.
func (ctx *MahresourcesContext) dispatchBinding(userID uint) (*MahresourcesContext, error) {
	if userID == 0 {
		return ctx, nil
	}
	bounded, cancel := context.WithTimeout(context.Background(), dispatchCheckReadBound)
	defer cancel()
	var db = ctx.db
	if db != nil {
		db = db.WithContext(bounded)
	}
	principal, deleted, err := accountLookup(db, userID)
	if err != nil {
		return nil, err
	}
	if deleted {
		return nil, errDispatchAccountDeleted
	}
	bound, err := ctx.withPrincipalWithin(bounded, principal)
	if err != nil {
		return nil, err
	}
	if bound.db != nil && bound.db.Statement != nil && bound.db.Statement.Context != nil {
		bound.db = bound.db.WithContext(context.WithoutCancel(bound.db.Statement.Context))
	}
	return bound, nil
}

// dispatchBindingAccount is dispatchBinding for a caller that must accept the
// account before it is bound. It reads the user once under the same bound and
// hands that row to accept (nil when the account no longer exists). The reads
// end when parent does or the bound passes; the binding returned carries
// neither. An error
// from accept is returned as is, and otherwise the principal of that same row
// is bound, so the account accepted is the account bound.
func (ctx *MahresourcesContext) dispatchBindingAccount(parent context.Context, userID uint, accept func(*models.User) error) (*MahresourcesContext, error) {
	if parent == nil {
		parent = context.Background()
	}
	bounded, cancel := context.WithTimeout(parent, dispatchCheckReadBound)
	defer cancel()
	var db = ctx.db
	if db != nil {
		db = db.WithContext(bounded)
	}
	var user *models.User
	if db != nil {
		var row models.User
		err := db.Where("id = ?", userID).First(&row).Error
		switch {
		case err == nil:
			user = &row
		case !errors.Is(err, gorm.ErrRecordNotFound):
			return nil, err
		}
	}
	if err := accept(user); err != nil {
		return nil, err
	}
	if user == nil {
		return nil, errDispatchAccountDeleted
	}
	bound, err := ctx.withPrincipalWithin(bounded, auth.FromUser(user))
	if err != nil {
		return nil, err
	}
	if bound.db != nil && bound.db.Statement != nil && bound.db.Statement.Context != nil {
		bound.db = bound.db.WithContext(context.WithoutCancel(bound.db.Statement.Context))
	}
	return bound, nil
}

// dispatchCheckReadBound bounds each read dispatchBinding makes.
var dispatchCheckReadBound = 10 * time.Second
