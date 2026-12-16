package server

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// Limits on the audit rows refused sign-ins may write. They hold whatever
// LOGIN_MAX_ATTEMPTS says: unauthenticated traffic must not decide how fast
// log_entries grows.
const (
	// rejectedLoginWindow is how long one client IP + username pair is limited to
	// a single row.
	rejectedLoginWindow = time.Minute
	// rejectedLoginGlobalCap is the most rows all pairs together may write in one
	// window.
	rejectedLoginGlobalCap = 60
	// rejectedLoginMaxKeys bounds the pairs tracked at once; refusals from a new
	// pair while the table is full are counted globally.
	rejectedLoginMaxKeys = 10000
	// rejectedLoginKeyNameLimit caps the attacker-controlled username in a key.
	rejectedLoginKeyNameLimit = 255
)

// RejectedLoginClock is the time source of every rejectedLoginAudit made after
// it is set. It is exported only so the API tests can move time; production
// leaves it alone.
var RejectedLoginClock = time.Now

type rejectedLoginKeyState struct {
	windowStart time.Time
	suppressed  int
}

// rejectedLoginAudit decides which refused sign-ins become audit rows. The first
// refusal of a client IP + username pair in a window is written; later ones in
// that window are counted, and the next row written for the pair reports the
// count. A global cap per window and a bounded key table keep the total bounded
// however many distinct pairs an attacker invents.
type rejectedLoginAudit struct {
	mu   sync.Mutex
	now  func() time.Time
	keys map[string]*rejectedLoginKeyState

	globalStart      time.Time
	globalWritten    int
	globalSuppressed int
}

func newRejectedLoginAudit() *rejectedLoginAudit {
	return &rejectedLoginAudit{
		now:  func() time.Time { return RejectedLoginClock() },
		keys: make(map[string]*rejectedLoginKeyState),
	}
}

// rejectedLoginDecision says whether to write a row and what to report in it.
type rejectedLoginDecision struct {
	Write bool
	// SuppressedSinceLastEntry counts refusals of this pair folded into no row
	// since its previous row.
	SuppressedSinceLastEntry int
	// SuppressedElsewhere counts refusals of any pair dropped by the global cap
	// or the full key table since the previous row of any pair.
	SuppressedElsewhere int
}

func (a *rejectedLoginAudit) decide(ip, username string) rejectedLoginDecision {
	if len(username) > rejectedLoginKeyNameLimit {
		username = username[:rejectedLoginKeyNameLimit]
	}
	key := ip + "\x00" + username
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()

	if a.globalStart.IsZero() || now.Sub(a.globalStart) >= rejectedLoginWindow {
		a.globalStart = now
		a.globalWritten = 0
	}

	st, known := a.keys[key]
	if known && now.Sub(st.windowStart) < rejectedLoginWindow {
		st.suppressed++
		return rejectedLoginDecision{}
	}
	if !known && len(a.keys) >= rejectedLoginMaxKeys {
		a.pruneLocked(now)
		if len(a.keys) >= rejectedLoginMaxKeys {
			a.globalSuppressed++
			return rejectedLoginDecision{}
		}
	}
	if a.globalWritten >= rejectedLoginGlobalCap {
		a.globalSuppressed++
		return rejectedLoginDecision{}
	}

	d := rejectedLoginDecision{Write: true, SuppressedElsewhere: a.globalSuppressed}
	a.globalSuppressed = 0
	a.globalWritten++
	if known {
		d.SuppressedSinceLastEntry = st.suppressed
		st.windowStart, st.suppressed = now, 0
	} else {
		a.keys[key] = &rejectedLoginKeyState{windowStart: now}
	}
	return d
}

// pruneLocked drops pairs whose window ended. Their pending counts move to the
// global counter so they still surface in a later row.
func (a *rejectedLoginAudit) pruneLocked(now time.Time) {
	for k, st := range a.keys {
		if now.Sub(st.windowStart) >= rejectedLoginWindow {
			a.globalSuppressed += st.suppressed
			delete(a.keys, k)
		}
	}
}

// rejectedLoginRow builds the message and details of the row a decision allows.
func rejectedLoginRow(d rejectedLoginDecision) (string, map[string]interface{}) {
	message := "Rejected login"
	var notes []string
	var details map[string]interface{}
	if d.SuppressedSinceLastEntry > 0 || d.SuppressedElsewhere > 0 {
		details = map[string]interface{}{}
	}
	if d.SuppressedSinceLastEntry > 0 {
		details["suppressedSinceLastEntry"] = d.SuppressedSinceLastEntry
		notes = append(notes, fmt.Sprintf("%d more for this username and address folded in", d.SuppressedSinceLastEntry))
	}
	if d.SuppressedElsewhere > 0 {
		details["suppressedOtherAttempts"] = d.SuppressedElsewhere
		notes = append(notes, fmt.Sprintf("%d more from other usernames and addresses not recorded", d.SuppressedElsewhere))
	}
	if len(notes) > 0 {
		message += " (" + strings.Join(notes, "; ") + ")"
	}
	return message, details
}
