package application_context

import (
	"errors"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"mahresources/auth"
	"mahresources/models"
)

func assertNoUserCredentials(t *testing.T, ctx *MahresourcesContext, userID uint) {
	t.Helper()
	var sessions, tokens int64
	if err := ctx.db.Model(&models.Session{}).Where("user_id = ?", userID).Count(&sessions).Error; err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if err := ctx.db.Model(&models.ApiToken{}).Where("user_id = ?", userID).Count(&tokens).Error; err != nil {
		t.Fatalf("count tokens: %v", err)
	}
	if sessions != 0 || tokens != 0 {
		t.Fatalf("credentials remain: sessions=%d tokens=%d", sessions, tokens)
	}
}

func addUserCredentials(t *testing.T, ctx *MahresourcesContext, userID uint) (string, string) {
	t.Helper()
	session, _, err := ctx.CreateSession(userID, time.Hour, "", "")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	token, _, err := ctx.CreateApiToken(userID, "test", nil)
	if err != nil {
		t.Fatalf("create api token: %v", err)
	}
	return session, token
}

func TestEnsureAdminUserRevokesPrePromotionCredentials(t *testing.T) {
	ctx := newAuthTestContext(t)
	user, err := ctx.CreateUser(&UserInput{Username: "promote", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	oldSession, oldToken := addUserCredentials(t, ctx, user.ID)

	promoted, err := ctx.EnsureAdminUser("promote", "new-password")
	if err != nil {
		t.Fatalf("EnsureAdminUser: %v", err)
	}
	if promoted.Role != models.RoleAdmin || promoted.Disabled {
		t.Fatalf("not promoted to enabled admin: role=%s disabled=%v", promoted.Role, promoted.Disabled)
	}
	assertNoUserCredentials(t, ctx, user.ID)
	if _, _, err := ctx.ValidateSession(oldSession); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("pre-promotion session remains valid: %v", err)
	}
	if _, _, err := ctx.ValidateApiToken(oldToken); !errors.Is(err, ErrApiTokenInvalid) {
		t.Fatalf("pre-promotion token remains valid: %v", err)
	}
}

func TestAdminPasswordResetRevokesAllCredentials(t *testing.T) {
	ctx := newAuthTestContext(t)
	user, err := ctx.CreateUser(&UserInput{Username: "reset", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	addUserCredentials(t, ctx, user.ID)
	if err := ctx.SetUserPassword(user.ID, "new-password"); err != nil {
		t.Fatalf("SetUserPassword: %v", err)
	}
	assertNoUserCredentials(t, ctx, user.ID)
}

func TestChangeOwnPasswordRejectsOldPasswordAfterAdminReset(t *testing.T) {
	ctx := newStampTestContext(t, true)
	user, err := ctx.CreateUser(&UserInput{Username: "self-reset-race", Password: "old-password", Role: models.RoleEditor})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if err := ctx.SetUserPassword(user.ID, "admin-password"); err != nil {
		t.Fatalf("admin reset: %v", err)
	}
	if err := ctx.ChangeOwnPassword(user.ID, "old-password", "self-password", nil); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("stale self change err=%v, want ErrInvalidCredentials", err)
	}
	if _, err := ctx.AuthenticateUser(user.Username, "admin-password"); err != nil {
		t.Fatalf("completed admin reset must remain authoritative: %v", err)
	}
	if _, err := ctx.AuthenticateUser(user.Username, "self-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("stale self password overwrote admin reset: %v", err)
	}
}

func TestChangeOwnPasswordPreservesCurrentSessionOnly(t *testing.T) {
	ctx := newAuthTestContext(t)
	user, err := ctx.CreateUser(&UserInput{Username: "self", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	currentRaw, current, err := ctx.CreateSession(user.ID, time.Hour, "current", "")
	if err != nil {
		t.Fatalf("create current session: %v", err)
	}
	peerRaw, _, err := ctx.CreateSession(user.ID, time.Hour, "peer", "")
	if err != nil {
		t.Fatalf("create peer session: %v", err)
	}
	tokenRaw, _, err := ctx.CreateApiToken(user.ID, "cli", nil)
	if err != nil {
		t.Fatalf("create token: %v", err)
	}

	keep := current.TokenHash
	if err := ctx.ChangeOwnPassword(user.ID, "password1", "new-password", &keep); err != nil {
		t.Fatalf("ChangeOwnPassword: %v", err)
	}
	if _, _, err := ctx.ValidateSession(currentRaw); err != nil {
		t.Fatalf("current session revoked: %v", err)
	}
	if _, _, err := ctx.ValidateSession(peerRaw); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("peer session remains valid: %v", err)
	}
	if _, _, err := ctx.ValidateApiToken(tokenRaw); err != nil {
		t.Fatalf("API token should remain valid: %v", err)
	}
}

// pauseAtFirstUserRead parks the first users query on ctx until released.
func pauseAtFirstUserRead(t *testing.T, ctx *MahresourcesContext, name string) (reached chan struct{}, release func()) {
	t.Helper()
	reached = make(chan struct{})
	releaseChannel := make(chan struct{})
	release = releaseBarrier(t, releaseChannel)
	var once sync.Once
	if err := ctx.db.Callback().Query().After("gorm:query").Register(name, func(tx *gorm.DB) {
		if tx.Statement.Table == "users" {
			once.Do(func() {
				close(reached)
				<-releaseChannel
			})
		}
	}); err != nil {
		t.Fatalf("register user-read barrier: %v", err)
	}
	t.Cleanup(func() { _ = ctx.db.Callback().Query().Remove(name) })
	return reached, release
}

// ChangeOwnPassword verifies the current password before it takes the
// user-management lock (#96), as login does: a guest looping wrong guesses
// must not hold the process-wide lock across bcrypt.
func TestChangeOwnPasswordVerifiesOutsideTheMutationLock(t *testing.T) {
	contexts := newConcurrentApiTokenTestContexts(t, 2)
	user, err := contexts[0].CreateUser(&UserInput{Username: "self-verify", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	read, release := pauseAtFirstUserRead(t, contexts[0], "test:pause_change_own_password_read")
	changeDone := make(chan error, 1)
	go func() { changeDone <- contexts[0].ChangeOwnPassword(user.ID, "password1", "password3", nil) }()
	waitBarrier(t, read, "ChangeOwnPassword never read the stored credential")

	resetDone := make(chan error, 1)
	go func() { resetDone <- contexts[1].SetUserPassword(user.ID, "password2") }()
	assertCompletes(t, resetDone, "password reset was blocked while ChangeOwnPassword verified the current password")
	release()

	if err := <-changeDone; !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("change against a superseded password err=%v, want ErrInvalidCredentials", err)
	}
	if _, err := contexts[0].AuthenticateUser("self-verify", "password2"); err != nil {
		t.Fatalf("the reset must stay authoritative: %v", err)
	}
}

// The locked re-check compares the hash that was verified, never re-runs
// bcrypt: a reset to the same plaintext changes the salted hash, so the change
// is refused. Re-verifying the password under the lock would accept it.
func TestChangeOwnPasswordComparesTheHashItVerifiedNotThePassword(t *testing.T) {
	contexts := newConcurrentApiTokenTestContexts(t, 2)
	user, err := contexts[0].CreateUser(&UserInput{Username: "self-rehash", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	read, release := pauseAtFirstUserRead(t, contexts[0], "test:pause_change_own_password_rehash")
	changeDone := make(chan error, 1)
	go func() { changeDone <- contexts[0].ChangeOwnPassword(user.ID, "password1", "password3", nil) }()
	waitBarrier(t, read, "ChangeOwnPassword never read the stored credential")

	resetDone := make(chan error, 1)
	go func() { resetDone <- contexts[1].SetUserPassword(user.ID, "password1") }()
	assertCompletes(t, resetDone, "password reset to the same plaintext")
	release()

	if err := <-changeDone; !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("change whose verified hash was replaced err=%v, want ErrInvalidCredentials", err)
	}
}

// A disable that commits after the credential read but before the locked
// re-read leaves the hash untouched, so the hash compare alone would let the
// stale request replace a disabled account's password (R4-6).
func TestChangeOwnPasswordRefusesAccountDisabledDuringVerification(t *testing.T) {
	contexts := newConcurrentApiTokenTestContexts(t, 2)
	user, err := contexts[0].CreateUser(&UserInput{Username: "self-disabled", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	read, release := pauseAtFirstUserRead(t, contexts[0], "test:pause_change_own_password_disable")
	changeDone := make(chan error, 1)
	go func() { changeDone <- contexts[0].ChangeOwnPassword(user.ID, "password1", "password3", nil) }()
	waitBarrier(t, read, "ChangeOwnPassword never read the stored credential")

	disableDone := make(chan error, 1)
	go func() {
		_, err := contexts[1].UpdateUser(user.ID, &UserUpdate{Disabled: UserField[bool]{Set: true, Value: true}})
		disableDone <- err
	}()
	assertCompletes(t, disableDone, "disabling the account was blocked while ChangeOwnPassword verified")
	release()

	if err := <-changeDone; !errors.Is(err, ErrUserDisabled) {
		t.Fatalf("change on an account disabled mid-verification err=%v, want ErrUserDisabled", err)
	}
	stored, err := contexts[0].GetUser(user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !auth.CheckPassword(stored.PasswordHash, "password1") {
		t.Fatal("the stale request replaced a disabled account's password")
	}
}
