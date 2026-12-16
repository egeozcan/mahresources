package application_context

import (
	"bytes"
	"context"
	"image"
	stdpng "image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"mahresources/models"
	"mahresources/plugin_commands"
)

// seedFinishedCommandRun records a succeeded run owned by owner (or actorless)
// with one exchange file, out.bin.
func seedFinishedCommandRun(t *testing.T, ctx *MahresourcesContext, root, id string, owner *uint, actorless bool) {
	t.Helper()
	now := time.Now().UTC()
	finished := now.Add(time.Second)
	run := testRun(id, owner, actorless, now)
	require.NoError(t, ctx.CreateRun(run, testOutput(run.ID, now)))
	won, err := ctx.MarkRunRunning(run.ID, now)
	require.NoError(t, err)
	require.True(t, won)
	won, err = ctx.FinishRun(run.ID, plugin_commands.RunFinish{Status: plugin_commands.RunStatusSucceeded, FinishedAt: finished})
	require.NoError(t, err)
	require.True(t, won)
	runDir := filepath.Join(root, "plugin_exchange", run.PluginName, run.ID)
	require.NoError(t, os.MkdirAll(runDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(runDir, "out.bin"), []byte("payload"), 0o600))
}

func commandRunCount(t *testing.T, ctx *MahresourcesContext) int64 {
	t.Helper()
	var n int64
	require.NoError(t, ctx.db.Model(&models.PluginCommandRun{}).Count(&n).Error)
	return n
}

// mah.commands.run spawns a process as the service account, so it carries the
// write-role floor every other side-effecting plugin host call has: a guest
// reading a plugin page, and the deny-all identity of a deleted or disabled
// account, are refused before anything is recorded (#138).
func TestSubmitPluginCommandRequiresAWriteRole(t *testing.T) {
	ctx := newPluginCommandStoreTestContext(t)
	settings := commandDisableSettings{root: t.TempDir()}
	dispatcher := plugin_commands.NewDispatcher(plugin_commands.Dependencies{
		Store: ctx, Jobs: commandDisableJobs{}, Executor: commandDisableExecutor{},
		Settings: settings, Leases: plugin_commands.NewLeaseManager(),
	})
	installPluginCommandActiveForTest(ctx, dispatcher, plugin_commands.NewExchange(ctx, settings), nil)

	scope := &models.Group{Name: "commands-scope"}
	require.NoError(t, ctx.db.Create(scope).Error)
	guest := &models.User{Username: "command-guest", Role: models.RoleGuest, ScopeGroupId: &scope.ID}
	disabled := &models.User{Username: "command-off", Role: models.RoleEditor, Disabled: true}
	editor := &models.User{Username: "command-editor", Role: models.RoleEditor}
	for _, u := range []*models.User{guest, disabled, editor} {
		require.NoError(t, ctx.db.Create(u).Error)
	}
	deleted := uint(4242)

	for name, actor := range map[string]*uint{"guest": &guest.ID, "disabled": &disabled.ID, "deleted": &deleted} {
		t.Run(name, func(t *testing.T) {
			before := commandRunCount(t, ctx)
			_, err := ctx.SubmitPluginCommand(plugin_commands.CommandRequest{
				PluginName: "worker", PluginGeneration: 1, ActorUserID: actor,
			})
			require.ErrorIs(t, err, ErrRoleCapability)
			require.Equal(t, before, commandRunCount(t, ctx))
		})
	}

	// A writer, and the actorless caller (auth off, init), get past the role
	// floor; this request then fails on its (empty) declaration, not on the role.
	for name, actor := range map[string]*uint{"editor": &editor.ID, "no actor": nil} {
		t.Run(name, func(t *testing.T) {
			_, err := ctx.SubmitPluginCommand(plugin_commands.CommandRequest{
				PluginName: "worker", PluginGeneration: 1, ActorUserID: actor,
			})
			require.NotErrorIs(t, err, ErrRoleCapability)
		})
	}
}

// The exchange API is authorised by an id compare, so it re-reads the account
// as the rest of the plugin host does: a disabled or deleted owner reaches
// nothing, and a demoted owner may still read its runs but not discard them
// (#138).
func TestCommandExchangeResolvesTheActingAccount(t *testing.T) {
	ctx := newPluginCommandStoreTestContext(t)
	settings := commandDisableSettings{root: t.TempDir()}
	installPluginCommandActiveForTest(ctx, nil, plugin_commands.NewExchange(ctx, settings), nil)

	scope := &models.Group{Name: "exchange-scope"}
	require.NoError(t, ctx.db.Create(scope).Error)
	owner := &models.User{Username: "exchange-owner", Role: models.RoleUser}
	demoted := &models.User{Username: "exchange-demoted", Role: models.RoleUser}
	require.NoError(t, ctx.db.Create(owner).Error)
	require.NoError(t, ctx.db.Create(demoted).Error)
	seedFinishedCommandRun(t, ctx, settings.root, "owned-run", &owner.ID, false)
	seedFinishedCommandRun(t, ctx, settings.root, "demoted-run", &demoted.ID, false)

	access := plugin_commands.Access{PluginName: "worker", ActorUserID: &owner.ID}
	runs, err := ctx.CommandRuns(access)
	require.NoError(t, err)
	require.Len(t, runs, 1)

	require.NoError(t, ctx.db.Model(&models.User{}).Where("id = ?", owner.ID).Update("disabled", true).Error)
	_, err = ctx.CommandRuns(access)
	require.Error(t, err, "a disabled owner lists its runs")
	_, err = ctx.ListCommandFiles(access, "owned-run")
	require.Error(t, err, "a disabled owner lists a run's files")
	_, err = ctx.ReadCommandFile(access, "owned-run", "out.bin", 1024)
	require.Error(t, err, "a disabled owner reads a run's file")
	require.Error(t, ctx.DiscardCommandFile(access, "owned-run", "out.bin"), "a disabled owner discards a file")
	require.Error(t, ctx.DiscardCommandRun(access, "owned-run"), "a disabled owner discards a run")
	_, statErr := os.Stat(filepath.Join(settings.root, "plugin_exchange", "worker", "owned-run", "out.bin"))
	require.NoError(t, statErr, "the refused discard removed the file")

	require.NoError(t, ctx.db.Model(&models.User{}).Where("id = ?", demoted.ID).
		Updates(map[string]any{"role": models.RoleGuest, "scope_group_id": scope.ID}).Error)
	demotedAccess := plugin_commands.Access{PluginName: "worker", ActorUserID: &demoted.ID}
	body, err := ctx.ReadCommandFile(demotedAccess, "demoted-run", "out.bin", 1024)
	require.NoError(t, err)
	require.Equal(t, "payload", string(body))
	require.ErrorIs(t, ctx.DiscardCommandFile(demotedAccess, "demoted-run", "out.bin"), ErrRoleCapability)
	require.ErrorIs(t, ctx.DiscardCommandRun(demotedAccess, "demoted-run"), ErrRoleCapability)
}

// With auth off every caller is the one implicit administrator, but a schedule
// handler acts as the stored root admin while a page, action or hook acts as
// nobody. The exchange maps that nobody to the root admin, as the import path
// already did, so a page sees the runs its own schedule started (#139).
func TestAuthOffCommandExchangeSeesRootOwnedScheduleRuns(t *testing.T) {
	ctx := newPluginCommandStoreTestContext(t)
	ctx.Config.AuthEnabled = false
	root, err := ctx.EnsureRootAdmin()
	require.NoError(t, err)
	require.NoError(t, ctx.db.AutoMigrate(&models.Preview{}))
	settings := commandDisableSettings{root: t.TempDir()}
	installPluginCommandActiveForTest(ctx, nil, plugin_commands.NewExchange(ctx, settings), nil)
	seedFinishedCommandRun(t, ctx, settings.root, "sched-run", &root.ID, false)
	seedFinishedCommandRun(t, ctx, settings.root, "actorless-run", nil, true)

	access := plugin_commands.Access{PluginName: "worker"}
	runs, err := ctx.CommandRuns(access)
	require.NoError(t, err)
	ids := []string{}
	for _, run := range runs {
		ids = append(ids, run.ID)
	}
	require.ElementsMatch(t, []string{"sched-run", "actorless-run"}, ids)

	listing, err := ctx.ListCommandFiles(access, "sched-run")
	require.NoError(t, err)
	require.NotEmpty(t, listing.Entries)
	body, err := ctx.ReadCommandFile(access, "sched-run", "out.bin", 1024)
	require.NoError(t, err)
	require.Equal(t, "payload", string(body))

	target := &models.Resource{Name: "target.bin"}
	require.NoError(t, ctx.db.Create(target).Error)
	var png bytes.Buffer
	require.NoError(t, stdpng.Encode(&png, image.NewRGBA(image.Rect(0, 0, 4, 4))))
	require.NoError(t, os.WriteFile(filepath.Join(settings.root, "plugin_exchange", "worker", "sched-run", "thumb.png"), png.Bytes(), 0o600))
	require.NoError(t, ctx.SetCommandResourceThumbnail(context.Background(), access, "sched-run", "thumb.png", target.ID))
	var previews int64
	require.NoError(t, ctx.db.Model(&models.Preview{}).Where("resource_id = ?", target.ID).Count(&previews).Error)
	require.Positive(t, previews, "the staged image should be stored as the resource's preview")

	require.NoError(t, ctx.DiscardCommandFile(access, "sched-run", "out.bin"))
	require.NoError(t, ctx.DiscardCommandRun(access, "sched-run"))

	// The mapping is auth-off only: with auth on, an actorless caller still sees
	// nothing of a root-owned run.
	ctx.Config.AuthEnabled = true
	seedFinishedCommandRun(t, ctx, settings.root, "root-run", &root.ID, false)
	_, err = ctx.ListCommandFiles(access, "root-run")
	require.Error(t, err)
	runs, err = ctx.CommandRuns(access)
	require.NoError(t, err)
	for _, run := range runs {
		require.NotEqual(t, "root-run", run.ID)
	}
}

// mah.fs.create_resource imports an exchange file as a new resource, so it is
// refused at submit time for an actor that cannot write, as mah.commands.run
// and the discards are: a guest, and a disabled or deleted account, get the
// refusal before any import is recorded, not later from the worker.
func TestSubmitCommandImportRequiresAWriteRole(t *testing.T) {
	ctx := newPluginCommandStoreTestContext(t)
	settings := commandDisableSettings{root: t.TempDir()}
	dispatcher := plugin_commands.NewDispatcher(plugin_commands.Dependencies{
		Store: ctx, Jobs: commandDisableJobs{}, Executor: commandDisableExecutor{},
		Settings: settings, Leases: plugin_commands.NewLeaseManager(),
	})
	installPluginCommandActiveForTest(ctx, dispatcher, plugin_commands.NewExchange(ctx, settings), nil)

	guest := &models.User{Username: "import-guest", Role: models.RoleGuest}
	disabled := &models.User{Username: "import-off", Role: models.RoleEditor}
	require.NoError(t, ctx.db.Create(guest).Error)
	require.NoError(t, ctx.db.Create(disabled).Error)
	seedFinishedCommandRun(t, ctx, settings.root, "guest-run", &guest.ID, false)
	seedFinishedCommandRun(t, ctx, settings.root, "off-run", &disabled.ID, false)
	require.NoError(t, ctx.db.Model(&models.User{}).Where("id = ?", disabled.ID).Update("disabled", true).Error)
	deleted := uint(4243)

	importCount := func() int64 {
		var n int64
		require.NoError(t, ctx.db.Model(&models.PluginCommandImport{}).Count(&n).Error)
		return n
	}
	for name, c := range map[string]struct {
		run   string
		actor *uint
	}{
		"guest":    {"guest-run", &guest.ID},
		"disabled": {"off-run", &disabled.ID},
		"deleted":  {"guest-run", &deleted},
	} {
		t.Run(name, func(t *testing.T) {
			before := importCount()
			_, err := ctx.SubmitCommandImport(plugin_commands.ImportSubmission{
				Access:      plugin_commands.Access{PluginName: "worker", ActorUserID: c.actor},
				RunID:       c.run,
				Name:        "out.bin",
				ActorUserID: c.actor,
			})
			require.Error(t, err)
			if name == "guest" {
				require.ErrorIs(t, err, ErrRoleCapability)
			}
			require.Equal(t, before, importCount(), "the refused import was recorded")
		})
	}
}
