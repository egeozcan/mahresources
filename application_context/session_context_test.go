package application_context

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"mahresources/models"

	"gorm.io/gorm"
)

func TestCreateAndValidateSession(t *testing.T) {
	ctx := newAuthTestContext(t)
	u, _ := ctx.CreateUser(&UserInput{Username: "sess", Password: "password1", Role: models.RoleUser})

	raw, session, err := ctx.CreateSession(u.ID, time.Hour, "agent", "1.2.3.4")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if raw == "" || session.TokenHash == raw {
		t.Error("raw token must be returned and must differ from the stored hash")
	}

	got, _, err := ctx.ValidateSession(raw)
	if err != nil {
		t.Fatalf("ValidateSession: %v", err)
	}
	if got.ID != u.ID {
		t.Errorf("validated wrong user: %d", got.ID)
	}

	if _, _, err := ctx.ValidateSession("not-a-real-token"); !errors.Is(err, ErrSessionInvalid) {
		t.Errorf("bogus token: got %v", err)
	}
	if _, _, err := ctx.ValidateSession(""); !errors.Is(err, ErrSessionInvalid) {
		t.Errorf("empty token: got %v", err)
	}
}

type loginResult struct {
	raw string
	err error
}

// pauseAfterCredentialRead stops a login between reading the stored credential
// and minting the session — the window in which a concurrent reset must be
// noticed.
func pauseAfterCredentialRead(t *testing.T, ctx *MahresourcesContext, name string) (reached chan struct{}, release func()) {
	t.Helper()
	reached = make(chan struct{})
	releaseChannel := make(chan struct{})
	release = releaseBarrier(t, releaseChannel)
	var once sync.Once
	if err := ctx.db.Callback().Query().After("gorm:query").Register(name, func(tx *gorm.DB) {
		if tx.Statement.Table == "users" && strings.Contains(tx.Statement.SQL.String(), "username") {
			once.Do(func() {
				close(reached)
				<-releaseChannel
			})
		}
	}); err != nil {
		t.Fatalf("register credential-read barrier: %v", err)
	}
	t.Cleanup(func() { _ = ctx.db.Callback().Query().Remove(name) })
	return reached, release
}

// observeMutationLockAttempt signals when an operation on ctx reaches the SQLite
// user-management lock. That lock is the writer lock, which the server's driver takes
// when the operation's transaction begins, so a transaction waiting for it has issued
// no statement a callback could see; what shows it is the transaction holding a
// connection. ctx's pool must therefore have no other user while this is armed.
func observeMutationLockAttempt(t *testing.T, ctx *MahresourcesContext) chan struct{} {
	t.Helper()
	sqlDB, err := ctx.db.DB()
	if err != nil {
		t.Fatalf("reach the pool: %v", err)
	}
	attempted := make(chan struct{})
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for sqlDB.Stats().InUse == 0 {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
		}
		close(attempted)
	}()
	return attempted
}

// A login verifies the password before it takes the user-management lock, so
// hashing — tens of milliseconds of bcrypt on an unauthenticated request — must
// not block user management. Holding that lock across the compare is what let a
// handful of anonymous login attempts stall every writer in the process.
func TestAuthenticateAndCreateSessionVerifiesCredentialOutsideTheMutationLock(t *testing.T) {
	contexts := newConcurrentApiTokenTestContexts(t, 2)
	user, err := contexts[0].CreateUser(&UserInput{Username: "login-verify", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	credentialsRead, releaseLogin := pauseAfterCredentialRead(t, contexts[0], "test:pause_login_after_credentials")

	loginDone := make(chan loginResult, 1)
	go func() {
		_, raw, _, loginErr := contexts[0].AuthenticateAndCreateSession("login-verify", "password1", time.Hour, "agent", "127.0.0.1")
		loginDone <- loginResult{raw: raw, err: loginErr}
	}()
	waitBarrier(t, credentialsRead, "login never read the stored credential")

	resetDone := make(chan error, 1)
	go func() { resetDone <- contexts[1].SetUserPassword(user.ID, "password2") }()
	assertCompletes(t, resetDone, "password reset was blocked while a login verified its password")
	releaseLogin()

	// The reset won, so the hash the login verified is stale and the session must
	// be refused rather than minted against a superseded password.
	login := <-loginDone
	if !errors.Is(login.err, ErrInvalidCredentials) {
		t.Fatalf("login against a superseded password err=%v, want ErrInvalidCredentials", login.err)
	}
	var sessions int64
	if err := contexts[0].db.Model(&models.Session{}).Where("user_id = ?", user.ID).Count(&sessions).Error; err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if sessions != 0 {
		t.Fatalf("refused login left %d session rows behind", sessions)
	}
}

// The test above pins *when* the credential is read; this one pins *what the
// locked re-check compares*, which is what keeps bcrypt out of the lock.
//
// Swapping `user.PasswordHash != verified.PasswordHash` for
// `!auth.CheckPassword(user.PasswordHash, password)` reads as the more defensive
// choice — re-verify the password rather than trust a string comparison — and it
// silently puts ~45ms of hashing back inside the process-wide lock, which is the
// entire defect this design exists to avoid. Ordering tests cannot see it: the
// first compare still happens outside.
//
// A reset to the *same plaintext* separates the two. bcrypt salts every write, so
// the stored hash changes while the password does not: comparing hashes refuses
// the superseded login, re-verifying the password mints it.
func TestAuthenticateAndCreateSessionComparesTheHashItVerifiedNotThePassword(t *testing.T) {
	contexts := newConcurrentApiTokenTestContexts(t, 2)
	user, err := contexts[0].CreateUser(&UserInput{Username: "login-rehash", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	credentialsRead, releaseLogin := pauseAfterCredentialRead(t, contexts[0], "test:pause_login_before_same_password_reset")

	loginDone := make(chan loginResult, 1)
	go func() {
		_, raw, _, loginErr := contexts[0].AuthenticateAndCreateSession("login-rehash", "password1", time.Hour, "agent", "127.0.0.1")
		loginDone <- loginResult{raw: raw, err: loginErr}
	}()
	waitBarrier(t, credentialsRead, "login never read the stored credential")

	resetDone := make(chan error, 1)
	go func() { resetDone <- contexts[1].SetUserPassword(user.ID, "password1") }()
	// assertCompletes consumes the result and fails on a non-nil error, so the
	// reset is known to have committed a freshly salted hash by the time the
	// login resumes. Never add a second bare receive here — it parks forever.
	assertCompletes(t, resetDone, "password reset to the same plaintext")
	releaseLogin()

	login := <-loginDone
	if !errors.Is(login.err, ErrInvalidCredentials) {
		t.Fatalf("login whose verified hash was replaced err=%v, want ErrInvalidCredentials "+
			"(the locked re-check must compare hashes, not re-run bcrypt under the lock)", login.err)
	}
	var sessions int64
	if err := contexts[0].db.Model(&models.Session{}).Where("user_id = ?", user.ID).Count(&sessions).Error; err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if sessions != 0 {
		t.Fatalf("refused login left %d session rows behind", sessions)
	}
}

// The other half of the invariant: a reset that arrives while the login holds
// the lock cannot commit until the session row exists, and then revokes it.
func TestAuthenticateAndCreateSessionSerializesPasswordReset(t *testing.T) {
	contexts := newConcurrentApiTokenTestContexts(t, 2)
	user, err := contexts[0].CreateUser(&UserInput{Username: "login-race", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	sessionInsert := make(chan struct{})
	releaseInsertChannel := make(chan struct{})
	releaseInsert := releaseBarrier(t, releaseInsertChannel)
	var insertOnce sync.Once
	if err := contexts[0].db.Callback().Create().Before("gorm:create").Register("test:pause_login_session_insert", func(tx *gorm.DB) {
		if tx.Statement.Table == "sessions" {
			insertOnce.Do(func() {
				close(sessionInsert)
				<-releaseInsertChannel
			})
		}
	}); err != nil {
		t.Fatalf("register session insert barrier: %v", err)
	}
	t.Cleanup(func() { _ = contexts[0].db.Callback().Create().Remove("test:pause_login_session_insert") })

	resetAttempted := observeMutationLockAttempt(t, contexts[1])

	loginDone := make(chan loginResult, 1)
	go func() {
		_, raw, _, loginErr := contexts[0].AuthenticateAndCreateSession("login-race", "password1", time.Hour, "agent", "127.0.0.1")
		loginDone <- loginResult{raw: raw, err: loginErr}
	}()
	waitBarrier(t, sessionInsert, "login never reached the session insert inside the mutation lock")

	resetDone := make(chan error, 1)
	go func() { resetDone <- contexts[1].SetUserPassword(user.ID, "password2") }()
	waitBarrier(t, resetAttempted, "password reset never attempted the mutation lock")
	assertStillBlocked(t, resetDone, "password reset was not serialized behind the login holding the mutation lock")
	releaseInsert()

	login := <-loginDone
	if login.err != nil {
		t.Fatalf("login: %v", login.err)
	}
	if err := <-resetDone; err != nil {
		t.Fatalf("reset: %v", err)
	}
	if _, _, err := contexts[0].ValidateSession(login.raw); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("session created by a racing old-password login survived reset: %v", err)
	}
}

func TestSessionExpiry(t *testing.T) {
	ctx := newAuthTestContext(t)
	u, _ := ctx.CreateUser(&UserInput{Username: "exp", Password: "password1", Role: models.RoleUser})

	raw, _, _ := ctx.CreateSession(u.ID, -time.Hour, "", "")
	if _, _, err := ctx.ValidateSession(raw); !errors.Is(err, ErrSessionInvalid) {
		t.Errorf("expired session should be invalid, got %v", err)
	}
}

func TestRevokeSession(t *testing.T) {
	ctx := newAuthTestContext(t)
	u, _ := ctx.CreateUser(&UserInput{Username: "rev", Password: "password1", Role: models.RoleUser})
	raw, _, _ := ctx.CreateSession(u.ID, time.Hour, "", "")

	if err := ctx.RevokeSession(raw); err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}
	if _, _, err := ctx.ValidateSession(raw); !errors.Is(err, ErrSessionInvalid) {
		t.Errorf("revoked session should be invalid, got %v", err)
	}
}

func TestValidateSession_DisabledUser(t *testing.T) {
	ctx := newAuthTestContext(t)
	u, _ := ctx.CreateUser(&UserInput{Username: "dis", Password: "password1", Role: models.RoleUser})
	raw, _, _ := ctx.CreateSession(u.ID, time.Hour, "", "")

	u.Disabled = true
	ctx.db.Save(u)
	if _, _, err := ctx.ValidateSession(raw); !errors.Is(err, ErrUserDisabled) {
		t.Errorf("disabled user session should be rejected, got %v", err)
	}
}

func TestRevokeUserSessionsAndCleanup(t *testing.T) {
	ctx := newAuthTestContext(t)
	u, _ := ctx.CreateUser(&UserInput{Username: "multi", Password: "password1", Role: models.RoleUser})
	r1, _, _ := ctx.CreateSession(u.ID, time.Hour, "", "")
	ctx.CreateSession(u.ID, time.Hour, "", "")

	if err := ctx.RevokeUserSessions(u.ID); err != nil {
		t.Fatalf("RevokeUserSessions: %v", err)
	}
	if _, _, err := ctx.ValidateSession(r1); !errors.Is(err, ErrSessionInvalid) {
		t.Errorf("all sessions should be revoked, got %v", err)
	}

	// Expired-session sweep.
	ctx.CreateSession(u.ID, -time.Hour, "", "")
	n, err := ctx.DeleteExpiredSessions()
	if err != nil {
		t.Fatalf("DeleteExpiredSessions: %v", err)
	}
	if n < 1 {
		t.Errorf("expected at least one expired session removed, got %d", n)
	}
}

func newSweepTestContext(t *testing.T) (*MahresourcesContext, *models.User) {
	t.Helper()
	ctx := newAuthTestContext(t)
	// The test database is a private in-memory one: a second pooled connection
	// would see an empty database, and the sweep runs on its own goroutine.
	sqlDB, err := ctx.db.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	u, err := ctx.CreateUser(&UserInput{Username: "sweep", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	return ctx, u
}

func waitSessionCount(t *testing.T, ctx *MahresourcesContext, userID uint, want int64, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var n int64
		if err := ctx.db.Model(&models.Session{}).Where("user_id = ?", userID).Count(&n).Error; err != nil {
			t.Fatalf("count sessions: %v", err)
		}
		if n == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %d rows, want %d", what, n, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func stopSweep(t *testing.T, cancel context.CancelFunc, done <-chan struct{}) {
	t.Helper()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("sweep did not stop after cancellation")
	}
}

// The sweep purges expired sessions as soon as it starts (#116). The interval
// is far longer than the assertion deadline, so only the immediate pass can
// satisfy it, and live sessions survive.
func TestStartExpiredSessionSweepPurgesImmediately(t *testing.T) {
	ctx, u := newSweepTestContext(t)
	if _, _, err := ctx.CreateSession(u.ID, -time.Minute, "", ""); err != nil {
		t.Fatalf("create expired session: %v", err)
	}
	live, _, err := ctx.CreateSession(u.ID, time.Hour, "", "")
	if err != nil {
		t.Fatalf("create live session: %v", err)
	}
	stop, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := ctx.StartExpiredSessionSweep(stop, time.Hour)
	waitSessionCount(t, ctx, u.ID, 1, "expired session still present after the startup sweep")
	stopSweep(t, cancel, done)
	if _, _, err := ctx.ValidateSession(live); err != nil {
		t.Fatalf("live session was purged: %v", err)
	}
}

// A session that expires after the first pass is removed by a later tick. The
// row is inserted only after the startup pass has emptied the table.
func TestStartExpiredSessionSweepPurgesPeriodically(t *testing.T) {
	ctx, u := newSweepTestContext(t)
	if _, _, err := ctx.CreateSession(u.ID, -time.Minute, "", ""); err != nil {
		t.Fatalf("create expired session: %v", err)
	}
	stop, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := ctx.StartExpiredSessionSweep(stop, 20*time.Millisecond)
	waitSessionCount(t, ctx, u.ID, 0, "expired session still present after the startup sweep")
	if _, _, err := ctx.CreateSession(u.ID, -time.Minute, "", ""); err != nil {
		t.Fatalf("create second expired session: %v", err)
	}
	waitSessionCount(t, ctx, u.ID, 0, "expired session still present after a periodic sweep")
	stopSweep(t, cancel, done)
}

// More expired rows than one batch are all purged, and the total is reported.
func TestDeleteExpiredSessionsLoopsAcrossBatches(t *testing.T) {
	ctx, u := newSweepTestContext(t)
	total := expiredSessionBatch*2 + 7
	rows := make([]models.Session, total)
	for i := range rows {
		rows[i] = models.Session{
			UserId: u.ID, TokenHash: fmt.Sprintf("%064d", i), CsrfToken: "c",
			ExpiresAt: time.Now().Add(-time.Minute), LastSeenAt: time.Now(),
		}
	}
	if err := ctx.db.CreateInBatches(rows, 200).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	live, _, err := ctx.CreateSession(u.ID, time.Hour, "", "")
	if err != nil {
		t.Fatalf("create live session: %v", err)
	}
	n, err := ctx.DeleteExpiredSessions()
	if err != nil {
		t.Fatalf("delete expired: %v", err)
	}
	if n != int64(total) {
		t.Fatalf("removed %d, want %d", n, total)
	}
	if _, _, err := ctx.ValidateSession(live); err != nil {
		t.Fatalf("live session was purged: %v", err)
	}
}

// Expired rows must not take the kept slots at the cap: after a TTL change a
// newer row can be expired while an older one is still valid (#116).
func TestAuthenticateAndCreateSessionExpiredRowsDoNotDisplaceLiveSessions(t *testing.T) {
	ctx := newAuthTestContext(t)
	prev := maxSessionsPerUser
	maxSessionsPerUser = 3
	t.Cleanup(func() { maxSessionsPerUser = prev })
	u, err := ctx.CreateUser(&UserInput{Username: "ttl", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	now := time.Now()
	seed := func(i int, expires, seen time.Time) {
		if err := ctx.db.Create(&models.Session{
			UserId: u.ID, TokenHash: fmt.Sprintf("%064d", i), CsrfToken: "c",
			ExpiresAt: expires, LastSeenAt: seen,
		}).Error; err != nil {
			t.Fatalf("seed session: %v", err)
		}
	}
	seed(0, now.Add(time.Hour), now.Add(-3*time.Hour))    // older, still live
	seed(1, now.Add(-time.Minute), now.Add(-2*time.Hour)) // newer, expired
	seed(2, now.Add(-time.Minute), now.Add(-1*time.Hour)) // newest, expired
	_, raw, _, err := ctx.AuthenticateAndCreateSession("ttl", "password1", time.Hour, "", "")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if _, _, err := ctx.ValidateSession(raw); err != nil {
		t.Fatalf("the cookie just issued must validate: %v", err)
	}
	var live, expired int64
	ctx.db.Model(&models.Session{}).Where("user_id = ? AND token_hash = ?", u.ID, fmt.Sprintf("%064d", 0)).Count(&live)
	ctx.db.Model(&models.Session{}).Where("user_id = ? AND julianday(expires_at) <= julianday(?)", u.ID, time.Now().UTC()).Count(&expired)
	if live != 1 {
		t.Fatal("the older but still-valid session was evicted in favour of expired rows")
	}
	if expired != 0 {
		t.Fatalf("%d expired rows survived the eviction", expired)
	}
}

// A user holds at most maxSessionsPerUser browser sessions; a login past the
// cap evicts the least recently seen one instead of refusing (#116).
func TestAuthenticateAndCreateSessionCapsSessionsPerUser(t *testing.T) {
	ctx := newAuthTestContext(t)
	prev := maxSessionsPerUser
	maxSessionsPerUser = 3
	t.Cleanup(func() { maxSessionsPerUser = prev })
	u, err := ctx.CreateUser(&UserInput{Username: "capped", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	var raws []string
	for i := 0; i < 4; i++ {
		_, raw, _, err := ctx.AuthenticateAndCreateSession("capped", "password1", time.Hour, "", "")
		if err != nil {
			t.Fatalf("login %d: %v", i+1, err)
		}
		raws = append(raws, raw)
	}
	var n int64
	if err := ctx.db.Model(&models.Session{}).Where("user_id = ?", u.ID).Count(&n).Error; err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if n != 3 {
		t.Fatalf("user holds %d sessions, want the cap of 3", n)
	}
	if _, _, err := ctx.ValidateSession(raws[0]); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("oldest session should have been evicted, err=%v", err)
	}
	if _, _, err := ctx.ValidateSession(raws[3]); err != nil {
		t.Fatalf("newest session must be valid: %v", err)
	}
}

// The login that trips the cap must keep its own session even when the user's
// existing rows sort ahead of it (a backward clock correction leaves their
// last_seen_at in the future) (#116).
func TestAuthenticateAndCreateSessionKeepsItsOwnSessionWhenOthersSortAhead(t *testing.T) {
	ctx := newAuthTestContext(t)
	prev := maxSessionsPerUser
	maxSessionsPerUser = 3
	t.Cleanup(func() { maxSessionsPerUser = prev })
	u, err := ctx.CreateUser(&UserInput{Username: "ahead", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	future := time.Now().Add(24 * time.Hour)
	for i := 0; i < 3; i++ {
		if err := ctx.db.Create(&models.Session{
			UserId: u.ID, TokenHash: fmt.Sprintf("%064d", i), CsrfToken: "c",
			ExpiresAt: future, LastSeenAt: future.Add(time.Duration(i) * time.Minute),
		}).Error; err != nil {
			t.Fatalf("seed session: %v", err)
		}
	}
	_, raw, _, err := ctx.AuthenticateAndCreateSession("ahead", "password1", time.Hour, "", "")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if _, _, err := ctx.ValidateSession(raw); err != nil {
		t.Fatalf("the cookie just issued must validate: %v", err)
	}
	var n int64
	if err := ctx.db.Model(&models.Session{}).Where("user_id = ?", u.ID).Count(&n).Error; err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if n != 3 {
		t.Fatalf("user holds %d sessions, want the cap of 3", n)
	}
}

// An account that predates the cap may hold more sessions than fit in one
// statement's bind-parameter list; the login must still succeed and trim it
// (#116).
func TestAuthenticateAndCreateSessionTrimsLegacyBacklogAboveBindLimit(t *testing.T) {
	ctx := newAuthTestContext(t)
	u, err := ctx.CreateUser(&UserInput{Username: "legacy", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	const backlog = 40000
	past := time.Now().Add(-time.Hour)
	rows := make([]models.Session, backlog)
	for i := range rows {
		rows[i] = models.Session{
			UserId: u.ID, TokenHash: fmt.Sprintf("%064d", i), CsrfToken: "c",
			ExpiresAt: time.Now().Add(time.Hour), LastSeenAt: past.Add(time.Duration(i) * time.Second),
		}
	}
	if err := ctx.db.CreateInBatches(rows, 1000).Error; err != nil {
		t.Fatalf("seed backlog: %v", err)
	}
	_, raw, _, err := ctx.AuthenticateAndCreateSession("legacy", "password1", time.Hour, "", "")
	if err != nil {
		t.Fatalf("login with a legacy backlog: %v", err)
	}
	if _, _, err := ctx.ValidateSession(raw); err != nil {
		t.Fatalf("the cookie just issued must validate: %v", err)
	}
	var n int64
	if err := ctx.db.Model(&models.Session{}).Where("user_id = ?", u.ID).Count(&n).Error; err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if n != int64(maxSessionsPerUser) {
		t.Fatalf("user holds %d sessions, want %d", n, maxSessionsPerUser)
	}
}
