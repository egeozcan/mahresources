//go:build postgres && json1 && fts5

package application_context

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mahresources/models"
)

// A user mutation (password reset, disable, delete) deletes the user's sessions
// under the user-management lock, while the expiry sweep takes no lock. A plain
// DELETE in the sweep would wait on rows such a transaction holds, and since the
// two visit rows in different index orders they can deadlock (#116). The sweep
// must instead skip rows another transaction holds, return promptly without
// error, and delete everything else.
func TestExpiredSessionSweepSkipsRowsHeldByAUserMutationPG(t *testing.T) {
	ctx := newPostgresUserJobContext(t)
	victim, err := ctx.CreateUser(&UserInput{Username: "victim", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create victim: %v", err)
	}
	other, err := ctx.CreateUser(&UserInput{Username: "other", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create other: %v", err)
	}

	past := time.Now().Add(-time.Hour)
	seed := func(userID uint, n, offset int) []uint {
		var ids []uint
		for i := 0; i < n; i++ {
			s := models.Session{
				UserId: userID, TokenHash: fmt.Sprintf("%064d", offset+i), CsrfToken: "c",
				ExpiresAt: past, LastSeenAt: past,
			}
			if err := ctx.db.Create(&s).Error; err != nil {
				t.Fatalf("seed: %v", err)
			}
			ids = append(ids, s.ID)
		}
		return ids
	}
	held := seed(victim.ID, 4, 0) // held by the "password reset" transaction
	seed(victim.ID, 3, 100)       // the same user's rows it has not reached
	seed(other.ID, 3, 200)        // another user's expired rows
	live := models.Session{UserId: victim.ID, TokenHash: fmt.Sprintf("%064d", 999), CsrfToken: "c",
		ExpiresAt: time.Now().Add(time.Hour), LastSeenAt: time.Now()}
	if err := ctx.db.Create(&live).Error; err != nil {
		t.Fatalf("seed live: %v", err)
	}

	// The reset-style transaction deletes some of the user's rows and has not
	// committed, so it holds their row locks.
	holder := ctx.db.Begin()
	if holder.Error != nil {
		t.Fatalf("begin: %v", holder.Error)
	}
	released := false
	t.Cleanup(func() {
		if !released {
			holder.Rollback()
		}
	})
	if err := holder.Where("id IN ?", held).Delete(&models.Session{}).Error; err != nil {
		t.Fatalf("hold rows: %v", err)
	}

	type result struct {
		n   int64
		err error
	}
	out := make(chan result, 1)
	go func() {
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		n, err := ctx.deleteExpiredSessions(c)
		out <- result{n, err}
	}()
	select {
	case r := <-out:
		if r.err != nil {
			t.Fatalf("sweep failed while rows were held: %v", r.err)
		}
		if r.n != 6 {
			t.Fatalf("sweep removed %d rows, want the 6 that were not held", r.n)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("sweep blocked on rows held by another transaction")
	}

	var remaining int64
	if err := ctx.db.Model(&models.Session{}).Where("id IN ?", held).Count(&remaining).Error; err != nil {
		t.Fatalf("count held: %v", err)
	}
	if remaining != int64(len(held)) {
		t.Fatalf("held rows visible = %d, want %d (holder not yet committed)", remaining, len(held))
	}

	if err := holder.Commit().Error; err != nil {
		t.Fatalf("commit holder: %v", err)
	}
	released = true

	var total int64
	if err := ctx.db.Model(&models.Session{}).Count(&total).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if total != 1 {
		t.Fatalf("%d rows remain, want only the live session", total)
	}
	if err := ctx.db.First(&models.Session{}, live.ID).Error; err != nil {
		t.Fatalf("live session purged: %v", err)
	}
}
