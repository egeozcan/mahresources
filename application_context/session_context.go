package application_context

import (
	"context"
	"errors"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"mahresources/auth"
	"mahresources/constants"
	"mahresources/models"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Session errors.
var (
	ErrSessionInvalid = errors.New("session invalid or expired")
	// ErrLoginUnavailable means the credential was never judged: the login could
	// not claim the user-management lock in time. It is deliberately distinct
	// from ErrInvalidCredentials so a database stall is reported as a transient
	// outage instead of being blamed on the password and charged to the login
	// rate limiter.
	ErrLoginUnavailable = errors.New("login temporarily unavailable")
)

// sessionTouchInterval throttles LastSeenAt writes so validating a session on
// every request does not produce a database write each time.
const sessionTouchInterval = time.Minute

// maxSessionsPerUser caps one account's browser sessions. A login past it
// evicts the least recently seen session rather than refusing, so the cap can
// never lock anyone out; it only stops a loop of valid logins (or a CI job
// running mr auth login) from growing the table without bound. A variable so
// tests can lower it.
var maxSessionsPerUser = 50

// ExpiredSessionSweepInterval is how often StartExpiredSessionSweep purges
// expired sessions.
const ExpiredSessionSweepInterval = time.Hour

// loginLockWait bounds how long minting a session waits for the user-management
// lock on PostgreSQL, where the advisory lock would otherwise wait forever.
// Long enough to ride out ordinary user-management mutations, short enough that
// a bulk group operation degrades logins to a fast retryable error rather than
// an unbounded hang. SQLite ignores it: its writer lock is already bounded by
// the connection's busy_timeout, which is longer but never infinite.
const loginLockWait = 2 * time.Second

// sessionNow is the clock that stamps and ranks sessions. A variable so tests
// can observe where in a login the stamp is taken and simulate a slow lock wait.
var sessionNow = time.Now

// CreateSession mints a new login session for an already-identified user and
// returns the raw token (to be placed in the cookie) plus the stored session
// record. It performs no credential check and takes no lock, so login handlers
// must use AuthenticateAndCreateSession instead: composing this with
// AuthenticateUser leaves a window in which a concurrent password reset, disable
// or delete commits between the two and the session outlives it.
func (ctx *MahresourcesContext) CreateSession(userID uint, ttl time.Duration, userAgent, ip string) (string, *models.Session, error) {
	raw, session, err := newSession(userID, userAgent, ip)
	if err != nil {
		return "", nil, err
	}
	stampSession(session, ttl)
	if err := ctx.db.Create(session).Error; err != nil {
		return "", nil, err
	}
	return raw, session, nil
}

// AuthenticateAndCreateSession verifies credentials and inserts the resulting
// browser session, re-checking the credential under the user-management lock so
// the two cannot interleave. A password reset, disable or delete that commits
// first replaces or removes the hash that was verified, so the insert is
// refused; one that commits afterwards deletes the new session.
//
// The bcrypt compare deliberately runs before the transaction opens. Holding the
// process-wide mutation lock (on SQLite, the database writer lock) across tens of
// milliseconds of hashing lets unauthenticated login traffic serialize every
// writer in the process. SetUserPassword hoists its own hashing out of its
// transaction for the same reason. What the lock has to cover is not the compare
// itself but the window between the compare and the insert, and comparing the
// stored hash to the one that was verified closes exactly that window at the cost
// of two index lookups.
func (ctx *MahresourcesContext) AuthenticateAndCreateSession(username, password string, ttl time.Duration, userAgent, ip string) (*models.User, string, *models.Session, error) {
	verified, err := ctx.AuthenticateUser(username, password)
	if err != nil {
		// This read runs before the transaction opens, so a busy database
		// surfaces here as a raw driver error and would miss the mapping applied
		// to the transaction's errors below. It is the same outage and deserves
		// the same answer.
		if isLockContentionError(err) {
			return nil, "", nil, ErrLoginUnavailable
		}
		return nil, "", nil, err
	}

	raw, session, err := newSession(verified.ID, userAgent, ip)
	if err != nil {
		return nil, "", nil, err
	}

	var user models.User
	err = ctx.db.Transaction(func(tx *gorm.DB) error {
		if err := ctx.lockUserManagementMutationBounded(tx, loginLockWait); err != nil {
			return err
		}
		query := tx
		if ctx.Config.DbType == constants.DbTypePosgres {
			query = query.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := query.First(&user, verified.ID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				// The account was deleted between the compare and the lock.
				return ErrInvalidCredentials
			}
			return err
		}
		// Not a secret comparison: both operands are server-side values, so a
		// constant-time compare would buy nothing.
		if user.PasswordHash != verified.PasswordHash {
			return ErrInvalidCredentials
		}
		if user.Disabled {
			return ErrUserDisabled
		}
		// Every later request of an account with an unknown stored role is
		// refused (401), so a session for it would be a sign-in that signs in
		// nobody. Judged like a wrong password.
		if !auth.ValidAccountRole(&user) {
			return ErrInvalidCredentials
		}
		// Stamped only now that the lock is held: a wait for it that outlasts a
		// short ttl must not hand back a session that is already dead (R6-9).
		stampSession(session, ttl)
		if err := tx.Create(session).Error; err != nil {
			return err
		}
		// A replacement that has already expired (a ttl no longer than the time
		// since the stamp) must not push a live session out of its slot: roll
		// back, and let the caller retry.
		now := sessionNow().UTC()
		if !session.ExpiresAt.After(now) {
			return ErrLoginUnavailable
		}
		if err := evictSessionsOverCap(tx, sessionTextOrderExact(ctx.db), user.ID, session.ID, now); err != nil {
			return err
		}
		// The cap DELETE can outlast a short ttl (a row-lock wait on PostgreSQL),
		// and it has already pushed a live session out for this replacement. Judge
		// the replacement again before committing: if it died meanwhile, roll back
		// both the insert and the eviction (R7-3).
		if !session.ExpiresAt.After(sessionNow().UTC()) {
			return ErrLoginUnavailable
		}
		return nil
	})
	if err != nil {
		if isLockContentionError(err) {
			return nil, "", nil, ErrLoginUnavailable
		}
		return nil, "", nil, err
	}
	return &user, raw, session, nil
}

// newSession builds a session without timestamps; stampSession sets them.
func newSession(userID uint, userAgent, ip string) (string, *models.Session, error) {
	raw, err := auth.GenerateToken()
	if err != nil {
		return "", nil, err
	}
	csrf, err := auth.GenerateToken()
	if err != nil {
		return "", nil, err
	}
	return raw, &models.Session{
		UserId:    userID,
		TokenHash: auth.HashToken(raw),
		CsrfToken: csrf,
		UserAgent: userAgent,
		IP:        ip,
	}, nil
}

// stampSession sets the session's instants from one clock read. UTC, always:
// SQLite stores a time as text with the writer's offset, so only a constant
// offset makes text order equal instant order (see normalizeSessionTimestamps).
func stampSession(s *models.Session, ttl time.Duration) {
	now := sessionNow().UTC()
	s.CreatedAt = now
	s.ExpiresAt = now.Add(ttl)
	s.LastSeenAt = now
}

// ValidateSession resolves a raw cookie token to its user. It rejects expired
// sessions and disabled accounts, and refreshes LastSeenAt at most once per
// sessionTouchInterval.
func (ctx *MahresourcesContext) ValidateSession(rawToken string) (*models.User, *models.Session, error) {
	if rawToken == "" {
		return nil, nil, ErrSessionInvalid
	}
	var session models.Session
	err := ctx.db.Where("token_hash = ?", auth.HashToken(rawToken)).First(&session).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrSessionInvalid
		}
		return nil, nil, err
	}
	if time.Now().After(session.ExpiresAt) {
		// Best-effort cleanup of the expired row.
		ctx.db.Delete(&models.Session{}, session.ID)
		return nil, nil, ErrSessionInvalid
	}

	user, err := ctx.GetUser(session.UserId)
	if err != nil {
		return nil, nil, ErrSessionInvalid
	}
	if user.Disabled {
		return nil, nil, ErrUserDisabled
	}

	// Backfill a CSRF token for sessions created before the CsrfToken column
	// existed (in-place upgrade across the unreleased branch). Without this an
	// otherwise-valid session would be 403'd on every state-changing request
	// because the synchronizer-token check sees an empty expected token.
	if session.CsrfToken == "" {
		if tok, genErr := auth.GenerateToken(); genErr == nil {
			session.CsrfToken = tok
			ctx.db.Model(&models.Session{}).Where("id = ?", session.ID).Update("csrf_token", tok)
		}
	}

	if time.Since(session.LastSeenAt) > sessionTouchInterval {
		now := time.Now().UTC()
		touchSessionLastSeen(ctx.db, sessionTextOrderExact(ctx.db), session.ID, now)
		session.LastSeenAt = now
	}
	return user, &session, nil
}

// touchSessionLastSeen advances a session's last_seen_at to at, never back. Two
// requests can both read a stale value; the older one may write last, and a
// guard on the id alone would let it overwrite the newer committed instant and
// skew the per-user cap's recency ranking (R8-6). A tie is no regression.
func touchSessionLastSeen(db *gorm.DB, exact bool, id uint, at time.Time) {
	db.Model(&models.Session{}).
		Where("id = ? AND "+instantCmp(db, exact, "last_seen_at", "<"), id, at).
		Update("last_seen_at", at)
}

// RevokeSession deletes the session identified by a raw cookie token (logout).
func (ctx *MahresourcesContext) RevokeSession(rawToken string) error {
	if rawToken == "" {
		return nil
	}
	return ctx.db.Where("token_hash = ?", auth.HashToken(rawToken)).Delete(&models.Session{}).Error
}

// RevokeUserSessions deletes every session for a user (e.g. on password change
// or account disable).
func (ctx *MahresourcesContext) RevokeUserSessions(userID uint) error {
	return deleteUserSessions(ctx.db, userID, nil)
}

// GetSessionsForUser lists a user's active (non-expired) sessions, newest first.
func (ctx *MahresourcesContext) GetSessionsForUser(userID uint) ([]models.Session, error) {
	var sessions []models.Session
	exact := sessionTextOrderExact(ctx.db)
	err := ctx.db.Where("user_id = ? AND "+instantCmp(ctx.db, exact, "expires_at", ">"), userID, sessionNow().UTC()).
		Order(recencyOrder(ctx.db, exact, "DESC", false)).Find(&sessions).Error
	return sessions, err
}

// evictSessionsOverCap deletes a user's least recently seen sessions so that,
// with keepID (the session this login just inserted), at most
// maxSessionsPerUser remain. keepID is never deleted, even when older rows
// carry a later last_seen_at (a backward clock correction). One statement with
// a user-scoped subquery: an account that predates the cap can hold more rows
// than fit in a bind-parameter list, so no id is loaded or bound.
//
// Only unexpired rows compete for the kept slots: an expired row is dead
// whatever its last_seen_at, so it must not displace a live session (a shortened
// TTL leaves a newer row expired while an older one is still valid).
func evictSessionsOverCap(tx *gorm.DB, exact bool, userID, keepID uint, now time.Time) error {
	// Per-user, so the set is small and an expression on the columns costs no
	// index. instantCmp compares instants: exact UTC text once normalised, and
	// julianday() before, because legacy rows carry other offsets.
	keep := tx.Model(&models.Session{}).Select("id").
		Where("user_id = ? AND id <> ? AND "+instantCmp(tx, exact, "expires_at", ">"), userID, keepID, now).
		Order(recencyOrder(tx, exact, "DESC", true)).
		Limit(maxSessionsPerUser - 1)
	return tx.Where("user_id = ? AND id <> ? AND id NOT IN (?)", userID, keepID, keep).
		Delete(&models.Session{}).Error
}

// instantCmp yields the SQL condition "col op ?" comparing a timestamp column
// with one bound UTC time.Time by instant. Off SQLite (timestamptz), and on
// SQLite once normalisation succeeded (exact, see sessionTextOrderExact), it is
// the plain text comparison: every stored value ends in "+00:00" and so does the
// bound, so text order is instant order at full precision and an index on col
// stays usable. Before that, legacy rows may carry other offsets, so it compares
// julianday() values, which parse the offset but round to the millisecond.
func instantCmp(db *gorm.DB, exact bool, col, op string) string {
	if db.Dialector.Name() == "sqlite" && !exact {
		return "julianday(" + col + ") " + op + " julianday(?)"
	}
	return col + " " + op + " ?"
}

// recencyOrder orders sessions by last_seen_at, newest first when dir is DESC.
// On SQLite, exact says normalizeSessionTimestampsOnce has succeeded for this
// database (see sessionTextOrderExact): every stored value then ends in
// "+00:00", so sorting the text itself is instant order at full precision (for
// equal-offset text a shorter fraction sorts before a longer one that extends it
// because '+' sorts below every digit). Until then rows may still carry legacy
// offsets, so it orders by julianday(), which parses the offset (exact to the
// millisecond), falling back to the raw text and then the id. withID adds the id
// as the final tie-breaker. Expiry and touch comparisons use instantCmp,
// which follows the same flag.
func recencyOrder(db *gorm.DB, exact bool, dir string, withID bool) string {
	o := "last_seen_at " + dir
	if db.Dialector.Name() == "sqlite" {
		o = "CAST(last_seen_at AS TEXT) " + dir
		if !exact {
			o = "julianday(last_seen_at) " + dir + ", " + o
		}
		if !withID {
			return o
		}
	}
	if withID {
		o += ", id " + dir
	}
	return o
}

// sessionTextOrderExact reports whether last_seen_at text order equals instant
// order for db: true off SQLite (timestamptz), and on SQLite only once
// normalizeSessionTimestampsOnce has succeeded for this handle. A failed or
// not-yet-run normalisation leaves legacy offsets in place, so the text order
// must not be trusted (R7-4).
func sessionTextOrderExact(db *gorm.DB) bool {
	if db.Dialector.Name() != "sqlite" {
		return true
	}
	v, ok := sessionNormalizers.Load(db.Dialector)
	if !ok {
		return false
	}
	return v.(*sessionNormalizer).done.Load()
}

// sessionNormalizer records, per database handle, that the one-time legacy
// timestamp rewrite has finished in this process.
type sessionNormalizer struct {
	mu sync.Mutex
	// done is atomic so sessionTextOrderExact can read it without waiting on mu,
	// which the rewrite holds while it waits for SQLite's writer lock (a login
	// transaction that held that lock and waited on mu would deadlock with it).
	done atomic.Bool
}

// sessionNormalizers is keyed by the handle's Dialector, the one value every
// session, WithContext copy and transaction derived from one opened database
// shares (GORM copies the *gorm.Config on each of them), so a per-request or
// transactional handle sees the same flag as the sweep's.
var sessionNormalizers sync.Map // gorm.Dialector -> *sessionNormalizer

// normalizeSessionTimestampsFn is the rewrite normalizeSessionTimestampsOnce
// runs. A variable so tests can make it fail.
var normalizeSessionTimestampsFn = normalizeSessionTimestamps

// normalizeSessionTimestampsOnce runs normalizeSessionTimestamps the first time
// it is called for a database handle in this process and never again after it
// succeeds (a failure is retried by the next sweep). The repo has no
// versioned data-migration table for this, and rows only ever need rewriting
// once: everything the app has written since the UTC change is already UTC, so
// the routine sweep must not scan live sessions under SQLite's writer lock.
func normalizeSessionTimestampsOnce(c context.Context, db *gorm.DB) error {
	v, _ := sessionNormalizers.LoadOrStore(db.Dialector, &sessionNormalizer{})
	n := v.(*sessionNormalizer)
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.done.Load() {
		return nil
	}
	if err := normalizeSessionTimestampsFn(c, db); err != nil {
		return err
	}
	n.done.Store(true)
	return nil
}

// normalizeSessionTimestamps rewrites SQLite session timestamps that carry a
// non-UTC offset (rows written before the app stored UTC) to the UTC form the
// app now writes. Afterwards every stored value ends in "+00:00", so the text
// comparison the sweep runs on the expires_at index equals the instant
// comparison. It advances by primary key: each step finds the upper id of the
// next expiredSessionBatch rows after the last one handled, then updates only
// that id range, so no statement scans the table or revisits an
// already-normalized prefix. strftime converts the offset to UTC and the
// original fractional digits are kept, so no precision is lost. Unparseable
// values (strftime NULL) are left alone.
func normalizeSessionTimestamps(c context.Context, db *gorm.DB) error {
	// The offset shift is whole minutes, so the fractional digits carry over
	// untouched: they are the text between the seconds (character 20 on) and
	// the trailing +HH:MM, kept only when the value has that shape.
	fix := func(col string) string {
		frac := "CASE WHEN substr(" + col + ", 20, 1) = '.' AND " + col + " GLOB '*[+-][0-9][0-9]:[0-9][0-9]' " +
			"THEN substr(" + col + ", 20, length(" + col + ") - 25) ELSE '' END"
		return "COALESCE(strftime('%Y-%m-%d %H:%M:%S', " + col + ") || " + frac + " || '+00:00', " + col + ")"
	}
	pending := func(col string) string {
		return "(" + col + " NOT LIKE '%+00:00' AND strftime('%s', " + col + ") IS NOT NULL)"
	}
	update := "UPDATE sessions SET expires_at = " + fix("expires_at") + ", last_seen_at = " + fix("last_seen_at") +
		" WHERE id > ? AND id <= ? AND (" + pending("expires_at") + " OR " + pending("last_seen_at") + ")"
	var after uint
	for {
		if err := c.Err(); err != nil {
			return err
		}
		var ids []uint
		if err := db.WithContext(c).Model(&models.Session{}).Where("id > ?", after).
			Order("id").Limit(expiredSessionBatch).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		upper := ids[len(ids)-1]
		if err := db.WithContext(c).Exec(update, after, upper).Error; err != nil {
			return err
		}
		after = upper
		if len(ids) < expiredSessionBatch {
			return nil
		}
	}
}

// StartExpiredSessionSweep purges expired sessions now and then every interval
// until stop is done; the returned channel closes when it has stopped. Nothing
// else removes a session whose cookie the browser discarded at expiry.
func (ctx *MahresourcesContext) StartExpiredSessionSweep(stop context.Context, interval time.Duration) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Normalise legacy timestamps here, not before returning: the caller is
		// still starting up, with no shutdown handling armed, and a long table
		// walk or a writer-lock wait must not delay or outlive it (R8-5). Until it
		// succeeds, ordering and expiry comparisons fall back to offset-aware
		// julianday() (see sessionTextOrderExact). A failure is logged and the
		// first sweep retries it.
		if ctx.Config.DbType != constants.DbTypePosgres {
			if err := normalizeSessionTimestampsOnce(stop, ctx.db); err != nil {
				log.Printf("Warning: session timestamp normalisation: %v", err)
			}
		}
		sweep := func() {
			if _, err := ctx.deleteExpiredSessions(stop); err != nil {
				log.Printf("Warning: expired session sweep: %v", err)
			}
		}
		sweep()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stop.Done():
				return
			case <-ticker.C:
				sweep()
			}
		}
	}()
	return done
}

// DeleteExpiredSessions purges expired sessions and returns how many were removed.
func (ctx *MahresourcesContext) DeleteExpiredSessions() (int64, error) {
	return ctx.deleteExpiredSessions(context.Background())
}

// expiredSessionBatch bounds one purge statement so it holds few row locks.
const expiredSessionBatch = 500

// expiredSessionBatchSelect is the statement that picks one purge batch
// (binds: cutoff, limit). The production sweep and the query-plan test share
// it, so the plan the test checks is the plan that runs.
func expiredSessionBatchSelect(lock string) string {
	return "SELECT id FROM sessions WHERE expires_at <= ? ORDER BY expires_at, id LIMIT ?" + lock
}

// deleteExpiredSessions is DeleteExpiredSessions bound to c, so a sweep
// blocked on the database gives up when shutdown cancels it. It deletes in
// bounded batches. On PostgreSQL each batch selects its rows FOR UPDATE SKIP
// LOCKED: the sweep takes no user-management lock, and a user mutation deletes
// the same rows in user_id order, so waiting on a row another transaction holds
// could deadlock with it. A skipped row is either being deleted by that
// transaction or is picked up by the next sweep. SQLite serializes writers, so
// the same batch needs no locking clause.
func (ctx *MahresourcesContext) deleteExpiredSessions(c context.Context) (int64, error) {
	lock := ""
	if ctx.Config.DbType == constants.DbTypePosgres {
		lock = " FOR UPDATE SKIP LOCKED"
	} else if err := normalizeSessionTimestampsOnce(c, ctx.db); err != nil {
		return 0, err
	}
	// Expiry order with id as the tie-breaker, so the batch seeks on the
	// expires_at index and touches only expired rows instead of scanning a live
	// prefix in id order under SQLite's writer lock. The bound is UTC to match
	// the UTC text stored (see normalizeSessionTimestampsOnce).
	query := "DELETE FROM sessions WHERE id IN (" + expiredSessionBatchSelect(lock) + ")"
	var total int64
	for {
		if err := c.Err(); err != nil {
			return total, err
		}
		res := ctx.db.WithContext(c).Exec(query, time.Now().UTC(), expiredSessionBatch)
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
		if res.RowsAffected < expiredSessionBatch {
			return total, nil
		}
	}
}
