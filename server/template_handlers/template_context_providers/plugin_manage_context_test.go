package template_context_providers

import (
	"os"
	"strings"
	"testing"
	"time"

	"mahresources/models"
	"mahresources/plugin_system"
)

func TestCommandConfirmationSelectsOnlyADiscoveredCommandPlugin(t *testing.T) {
	plugins := []pluginDisplay{
		{Name: "plain"},
		{Name: "command", Commands: []plugin_system.CommandDisplay{{Name: "run", DisplayArgv: "tool", TimeoutSeconds: 3600}}},
	}
	if got := commandConfirmationPlugin(plugins, "missing"); got != nil {
		t.Fatalf("unknown query selected %+v", got)
	}
	if got := commandConfirmationPlugin(plugins, "plain"); got != nil {
		t.Fatalf("commandless plugin selected %+v", got)
	}
	got := commandConfirmationPlugin(plugins, " command ")
	if got == nil || got.Name != "command" || got.Commands[0].DisplayArgv != "tool" {
		t.Fatalf("valid command plugin was not selected exactly: %+v", got)
	}
}

func TestPluginCommandWarningAndConfirmationStayExplicit(t *testing.T) {
	source, err := os.ReadFile("../../../templates/managePlugins.tpl")
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	for _, phrase := range []string{
		"server service account",
		"operator-configured plugin-command path",
		"not sandboxed",
		"unrestricted networking including private and",
		"loopback addresses",
		"anything the OS account can read",
		"sibling plugin exchange folders",
		"Plugin-supplied parameter values",
		"interpreted as flags",
		"executable may itself be an interpreter",
		"separate",
		"db:write",
		"Input files:",
		"contents are not shown and are not reviewable",
		"until it is swept unless the plugin discards them",
		"Confirm and enable",
	} {
		if !strings.Contains(text, phrase) {
			t.Errorf("managePlugins.tpl command warning does not contain %q", phrase)
		}
	}
	for _, testid := range []string{
		`data-testid="plugin-command-confirmation-inputs-{{ command.Name }}"`,
		`data-testid="plugin-command-inputs-{{ command.Name }}"`,
	} {
		if got := strings.Count(text, testid); got != 1 {
			t.Errorf("%s appears %d times; the warning panel and the confirmation step must both name the declared input files", testid, got)
		}
	}
	// Two forms carry confirm_commands: the separate enable confirmation, and
	// the update form of a git-installed plugin whose new version declares new
	// or changed commands. The update's warning must say everything the
	// enable confirmation says.
	if got := strings.Count(text, `name="confirm_commands"`); got != 2 {
		t.Fatalf("confirm_commands appears %d times; only the enable confirmation and the update form may carry it", got)
	}
	start := strings.Index(text, `data-testid="plugin-update-commands-`)
	end := strings.Index(text, `action="/v1/plugin/update"`)
	if start < 0 || end < start {
		t.Fatal("the update form's command warning is missing or follows the form")
	}
	updateWarning := text[start:end]
	for _, phrase := range []string{
		"server service account",
		"operator-configured plugin-command path",
		"not sandboxed",
		"unrestricted networking including private and",
		"loopback addresses",
		"anything the OS account can read",
		"sibling plugin exchange folders",
		"Plugin-supplied parameter values",
		"interpreted as flags",
		"executable may itself be an interpreter",
		"db:write",
		"Input files:",
		"contents are not shown and are not reviewable",
	} {
		if !strings.Contains(updateWarning, phrase) {
			t.Errorf("the update form's command warning does not contain %q", phrase)
		}
	}
	if strings.Contains(text, "command.DisplayArgv|safe") {
		t.Fatal("command argv bypasses Pongo2 escaping")
	}
}

func TestScheduledDownloadStatusLabelOnlyStopsOwnerlessPending(t *testing.T) {
	cases := []struct {
		name   string
		status string
		owned  bool
		want   string
	}{
		{name: "owned pending", status: "pending", owned: true, want: "pending"},
		{name: "ownerless pending", status: "pending", owned: false, want: "stopped"},
		{name: "ownerless submitted", status: "submitted", owned: false, want: "submitted"},
		{name: "ownerless failed", status: "failed", owned: false, want: "failed"},
		{name: "ownerless cancelled", status: "cancelled", owned: false, want: "cancelled"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scheduledDownloadStatusLabel(tc.status, tc.owned); got != tc.want {
				t.Fatalf("template status label = %q, want %q", got, tc.want)
			}
		})
	}
}

type scheduledDownloadListerStub struct {
	PluginManagePageContext
	rows []models.ScheduledDownload
}

func (s scheduledDownloadListerStub) PluginScheduledDownloadsFor(string) ([]models.ScheduledDownload, error) {
	return s.rows, nil
}

// A start_at row is stored in UTC and a delay row in the server's zone; the page
// prints the time without a zone, so both are shown in the server's zone.
func TestScheduledDownloadDueTimesAreShownInTheServersZone(t *testing.T) {
	due := time.Date(2026, 9, 26, 12, 53, 0, 0, time.UTC)
	displays := buildScheduledDownloadDisplays(scheduledDownloadListerStub{rows: []models.ScheduledDownload{
		{ID: 1, DueAt: due},
		{ID: 2, DueAt: due.In(time.FixedZone("elsewhere", -5*60*60))},
	}}, "feeds")
	for _, display := range displays {
		if display.DueAt.Location() != time.Local || !display.DueAt.Equal(due) {
			t.Fatalf("row %d is shown as %v, want %v in the server's zone", display.ID, display.DueAt, due.Local())
		}
	}
}
