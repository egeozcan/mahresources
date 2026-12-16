package application_context

import (
	"errors"
	"testing"

	"mahresources/jobs"
	"mahresources/models"
	"mahresources/plugin_system"
)

// closureJobCount counts the durable closure-backed plugin-action Jobs.
func closureJobCount(t *testing.T, ctx *MahresourcesContext) int {
	t.Helper()
	page, err := ctx.JobService().List(ctx.jobDeps(), jobs.Access{Administrator: true},
		jobs.Filter{Kinds: []string{JobKindPluginAction}}, jobs.Cursor{}, 200)
	if err != nil {
		t.Fatalf("list plugin-action jobs: %v", err)
	}
	n := 0
	for _, job := range page.Jobs {
		if pluginActionSubtypeOf(job.Summary) == pluginActionSubtypeClosure {
			n++
		}
	}
	return n
}

// A closure-backed mah.start_job is the same Job kind as a registered plugin
// action, so it carries the same write-role floor: a guest reading a plugin's
// page, or the deny-all identity of a deleted or disabled account, gets no
// durable Job and no background work (#155).
func TestStartClosureJobRequiresAWriteRole(t *testing.T) {
	ctx := newPluginActionJobContext(t)
	host := &pluginActionHostJobs{ctx: ctx}

	g := &models.Group{Name: "closure-scope"}
	if err := ctx.db.Create(g).Error; err != nil {
		t.Fatal(err)
	}
	guest, err := ctx.CreateUser(&UserInput{Username: "closure-guest", Password: "password1", Role: models.RoleGuest, ScopeGroupId: &g.ID})
	if err != nil {
		t.Fatal(err)
	}
	disabled, err := ctx.CreateUser(&UserInput{Username: "closure-off", Password: "password1", Role: models.RoleEditor})
	if err != nil {
		t.Fatal(err)
	}
	if err := ctx.db.Model(&models.User{}).Where("id = ?", disabled.ID).Update("disabled", true).Error; err != nil {
		t.Fatal(err)
	}
	editor, err := ctx.CreateUser(&UserInput{Username: "closure-editor", Password: "password1", Role: models.RoleEditor})
	if err != nil {
		t.Fatal(err)
	}

	for name, actor := range map[string]uint{"guest": guest.ID, "deleted": 4242, "disabled": disabled.ID} {
		t.Run(name, func(t *testing.T) {
			before := closureJobCount(t, ctx)
			ref, err := host.StartClosureJob(plugin_system.ClosureJobRequest{
				PluginName: pluginActionTestPlugin, Label: "refused work", ActorUserID: actor,
			})
			if !errors.Is(err, ErrRoleCapability) {
				t.Fatalf("StartClosureJob as %s = (%v, %v), want ErrRoleCapability", name, ref, err)
			}
			if after := closureJobCount(t, ctx); after != before {
				t.Fatalf("a refused closure still recorded a Job: %d -> %d", before, after)
			}
		})
	}

	for name, actor := range map[string]uint{"editor": editor.ID, "no actor": 0} {
		t.Run(name, func(t *testing.T) {
			ref, err := host.StartClosureJob(plugin_system.ClosureJobRequest{
				PluginName: pluginActionTestPlugin, Label: "allowed work", ActorUserID: actor,
			})
			if err != nil || ref == nil {
				t.Fatalf("StartClosureJob as %s = (%v, %v), want a Job", name, ref, err)
			}
		})
	}
}
