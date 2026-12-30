package commands

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mahresources/cmd/mr/client"
	"mahresources/cmd/mr/helptext"
	"mahresources/cmd/mr/output"

	"github.com/spf13/cobra"
)

//go:embed plugins_help/*.md
var pluginsHelpFS embed.FS

// NewPluginCmd returns the singular "plugin" command: enable/disable/scoped-access/settings/purge-data, and install/check-updates/update/uninstall from git.
func NewPluginCmd(c *client.Client, opts *output.Options) *cobra.Command {
	help := helptext.Load(pluginsHelpFS, "plugins_help/plugin.md")
	pluginCmd := &cobra.Command{
		Use:         "plugin",
		Short:       "Enable, disable, configure, install or update a plugin",
		Long:        help.Long,
		Annotations: help.Annotations,
	}

	pluginCmd.AddCommand(newPluginEnableCmd(c, opts))
	pluginCmd.AddCommand(newPluginDisableCmd(c, opts))
	pluginCmd.AddCommand(newPluginScopedAccessCmd(c, opts))
	pluginCmd.AddCommand(newPluginSchedulesCmd(c, opts))
	pluginCmd.AddCommand(newPluginScheduledDownloadsCmd(c, opts))
	pluginCmd.AddCommand(newPluginScheduleRunCmd(c, opts))
	pluginCmd.AddCommand(newPluginSettingsCmd(c, opts))
	pluginCmd.AddCommand(newPluginPurgeDataCmd(c, opts))
	pluginCmd.AddCommand(newPluginInstallCmd(c, opts))
	pluginCmd.AddCommand(newPluginCheckUpdatesCmd(c, opts))
	pluginCmd.AddCommand(newPluginUpdateCmd(c, opts))
	pluginCmd.AddCommand(newPluginUninstallCmd(c, opts))

	return pluginCmd
}

func newPluginEnableCmd(c *client.Client, opts *output.Options) *cobra.Command {
	help := helptext.Load(pluginsHelpFS, "plugins_help/plugin_enable.md")
	var confirmCommands bool
	var optional []string
	cmd := &cobra.Command{
		Use:         "enable <name>",
		Short:       "Enable a plugin",
		Long:        help.Long,
		Example:     help.Example,
		Annotations: help.Annotations,
		Args:        cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Server reads name from r.FormValue("name")
			formData := url.Values{}
			formData.Set("name", args[0])
			if confirmCommands {
				formData.Set("confirm_commands", "1")
			}
			decided := ""
			if cmd.Flags().Changed("optional") {
				// The field without a value first: it makes this a decision about all
				// of them, also when none is allowed.
				formData["optional"] = append([]string{""}, optional...)
				decided = " --optional=" + strings.Join(optional, ",")
			}

			var raw json.RawMessage
			if err := c.PostForm("/v1/plugin/enable", nil, formData, &raw); err != nil {
				var apiErr *client.APIError
				if !confirmCommands && errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict {
					var refusal struct {
						RequiresCommandConfirmation bool `json:"requiresCommandConfirmation"`
						Commands                    []struct {
							Name           string   `json:"name"`
							Argv           string   `json:"argv"`
							TimeoutSeconds int64    `json:"timeoutSeconds"`
							Inputs         []string `json:"inputs"`
						} `json:"commands"`
					}
					if json.Unmarshal(apiErr.Body, &refusal) == nil && refusal.RequiresCommandConfirmation {
						cmd.PrintErrln("WARNING: these commands run as the server service account. They are not sandboxed, have unrestricted networking including private and loopback addresses, and can read anything the OS account can read, including sibling plugin exchange folders.")
						cmd.PrintErrln("Plugin-supplied parameter values may be interpreted as flags or otherwise alter program behavior. A declared executable may itself be an interpreter and execute scripts or code.")
						cmd.PrintErrln("This plugin requests permission to run these server commands:")
						for _, command := range refusal.Commands {
							cmd.PrintErrf("  %s: %s (timeout %d seconds)\n", command.Name, command.Argv, command.TimeoutSeconds)
							if len(command.Inputs) > 0 {
								cmd.PrintErrf("    input files: %s (contents are not shown and are not reviewable; they stay in the private run folder until it is swept unless the plugin discards them)\n", strings.Join(command.Inputs, ", "))
							}
						}
						cmd.PrintErrf("Re-run with --confirm-commands: mr plugin enable %s --confirm-commands%s\n", args[0], decided)
					}
				}
				return err
			}

			if opts.JSON {
				output.PrintSingle(*opts, nil, raw)
			} else {
				output.PrintMessage("Plugin enabled successfully.")
				var enabled struct {
					Optional []struct {
						Name  string `json:"name"`
						Label string `json:"label"`
						State string `json:"state"`
					} `json:"optional_capabilities"`
				}
				if err := json.Unmarshal(raw, &enabled); err != nil {
					return err
				}
				for _, capability := range enabled.Optional {
					fmt.Fprintf(cmd.OutOrStdout(), "Optional capability %s: %s (%s)\n", capability.State, capability.Name, capability.Label)
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&confirmCommands, "confirm-commands", false, "Acknowledge and enable every command declared by this plugin")
	cmd.Flags().StringSliceVar(&optional, "optional", nil, "Optional capabilities to allow, comma-separated or repeated; the plugin's others are refused (--optional= refuses all)")
	return cmd
}

func newPluginDisableCmd(c *client.Client, opts *output.Options) *cobra.Command {
	help := helptext.Load(pluginsHelpFS, "plugins_help/plugin_disable.md")
	return &cobra.Command{
		Use:         "disable <name>",
		Short:       "Disable a plugin",
		Long:        help.Long,
		Example:     help.Example,
		Annotations: help.Annotations,
		Args:        cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			formData := url.Values{}
			formData.Set("name", args[0])

			var raw json.RawMessage
			if err := c.PostForm("/v1/plugin/disable", nil, formData, &raw); err != nil {
				return err
			}

			if opts.JSON {
				output.PrintSingle(*opts, nil, raw)
			} else {
				output.PrintMessage("Plugin disabled successfully.")
			}
			return nil
		},
	}
}

func newPluginScopedAccessCmd(c *client.Client, opts *output.Options) *cobra.Command {
	help := helptext.Load(pluginsHelpFS, "plugins_help/plugin_scoped_access.md")
	var allowed bool

	cmd := &cobra.Command{
		Use:         "scoped-access <name>",
		Short:       "Open or close a plugin to group-limited accounts",
		Long:        help.Long,
		Example:     help.Example,
		Annotations: help.Annotations,
		Args:        cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			formData := url.Values{}
			formData.Set("name", args[0])
			// The server reads absence as a revocation, because the manage page
			// posts a checkbox. Sending the decision explicitly both ways keeps
			// this command saying what the operator said.
			formData.Set("allowed", strconv.FormatBool(allowed))

			var raw json.RawMessage
			if err := c.PostForm("/v1/plugin/scopedAccess", nil, formData, &raw); err != nil {
				return err
			}

			if opts.JSON {
				output.PrintSingle(*opts, nil, raw)
			} else if allowed {
				output.PrintMessage("Plugin opened to group-limited accounts.")
			} else {
				output.PrintMessage("Plugin closed to group-limited accounts.")
			}
			return nil
		},
	}

	// Required rather than defaulted: a bool flag that defaults to false would
	// make the bare `mr plugin scoped-access my-plugin` a silent revocation.
	cmd.Flags().BoolVar(&allowed, "allowed", false, "Whether group-limited users and guests may reach this plugin (required)")
	cmd.MarkFlagRequired("allowed")

	return cmd
}

func newPluginSchedulesCmd(c *client.Client, opts *output.Options) *cobra.Command {
	help := helptext.Load(pluginsHelpFS, "plugins_help/plugin_schedules.md")

	return &cobra.Command{
		Use:         "schedules <name>",
		Short:       "List a plugin's recurring schedules",
		Long:        help.Long,
		Example:     help.Example,
		Annotations: help.Annotations,
		Args:        cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			query := url.Values{}
			query.Set("name", args[0])

			var raw json.RawMessage
			if err := c.Get("/v1/plugin/schedules", query, &raw); err != nil {
				return err
			}

			var schedules []struct {
				ScheduleID   string `json:"scheduleId"`
				EverySeconds int64  `json:"everySeconds"`
				Overlap      string `json:"overlap"`
				NextDueAt    string `json:"nextDueAt"`
				Runs         int64  `json:"runs"`
				LastStatus   string `json:"lastStatus"`
				Owned        bool   `json:"owned"`
				Registered   bool   `json:"registered"`
			}
			if err := json.Unmarshal(raw, &schedules); err != nil {
				// The raw body is still the answer in JSON mode, so a shape this
				// build does not recognise must not lose it.
				output.PrintRawJSON(raw)
				return nil
			}

			rows := make([][]string, 0, len(schedules))
			for _, sched := range schedules {
				// One column for the two ways a schedule stops, because "next due
				// in four minutes" is actively misleading for a row that will
				// never be claimed.
				state := "active"
				switch {
				case !sched.Owned:
					state = "stopped (no owner)"
				case !sched.Registered:
					state = "not declared"
				}
				last := sched.LastStatus
				if last == "" {
					last = "never run"
				}
				rows = append(rows, []string{
					sched.ScheduleID,
					(time.Duration(sched.EverySeconds) * time.Second).String(),
					sched.Overlap,
					state,
					sched.NextDueAt,
					strconv.FormatInt(sched.Runs, 10),
					last,
				})
			}
			output.Print(*opts, []string{"ID", "EVERY", "OVERLAP", "STATE", "NEXT DUE", "RUNS", "LAST"}, rows, raw)
			return nil
		},
	}
}

func newPluginScheduledDownloadsCmd(c *client.Client, opts *output.Options) *cobra.Command {
	help := helptext.Load(pluginsHelpFS, "plugins_help/plugin_scheduled_downloads.md")

	return &cobra.Command{
		Use:         "scheduled-downloads <name>",
		Short:       "List a plugin's deferred downloads",
		Long:        help.Long,
		Example:     help.Example,
		Annotations: help.Annotations,
		Args:        cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			query := url.Values{}
			query.Set("name", args[0])

			var raw json.RawMessage
			if err := c.Get("/v1/plugin/scheduled-downloads", query, &raw); err != nil {
				return err
			}

			var downloads []struct {
				ID        uint   `json:"id"`
				URL       string `json:"url"`
				DueAt     string `json:"dueAt"`
				Status    string `json:"status"`
				JobID     string `json:"jobId"`
				LastError string `json:"lastError"`
				Attempts  int    `json:"attempts"`
				Owned     bool   `json:"owned"`
			}
			if err := json.Unmarshal(raw, &downloads); err != nil {
				output.PrintRawJSON(raw)
				return nil
			}

			rows := make([][]string, 0, len(downloads))
			for _, dl := range downloads {
				state := pluginScheduledDownloadDisplayState(dl.Status, dl.Owned)
				detail := dl.JobID
				if dl.LastError != "" {
					if detail != "" {
						detail += " — "
					}
					detail += dl.LastError
				}
				rows = append(rows, []string{
					strconv.FormatUint(uint64(dl.ID), 10),
					dl.DueAt,
					state,
					strconv.Itoa(dl.Attempts),
					dl.URL,
					detail,
				})
			}
			output.Print(*opts, []string{"ID", "DUE", "STATE", "ATTEMPTS", "URL", "JOB / ERROR"}, rows, raw)
			return nil
		},
	}
}

func pluginScheduledDownloadDisplayState(status string, owned bool) string {
	if !owned && status == "pending" {
		return "stopped (no owner)"
	}
	return status
}

func newPluginScheduleRunCmd(c *client.Client, opts *output.Options) *cobra.Command {
	help := helptext.Load(pluginsHelpFS, "plugins_help/plugin_schedule_run.md")

	// Both inputs are positionals rather than flags. The sibling scoped-access
	// command makes --allowed a required flag, but that doctrine is about a flag
	// whose *default value is itself a decision* — a bare invocation there would
	// read as a silent revocation. Neither the plugin name nor the schedule id
	// has a meaningful default, so a flag would be a redundant second way to say
	// a required thing, and it would lose the positional-args rendering in the
	// generated docs page.
	return &cobra.Command{
		Use:         "schedule-run <name> <schedule-id>",
		Short:       "Run one of a plugin's schedules immediately",
		Long:        help.Long,
		Example:     help.Example,
		Annotations: help.Annotations,
		Args:        cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			formData := url.Values{}
			formData.Set("name", args[0])
			formData.Set("scheduleId", args[1])

			var raw json.RawMessage
			if err := c.PostForm("/v1/plugin/schedule/run", nil, formData, &raw); err != nil {
				return err
			}

			if opts.JSON {
				output.PrintSingle(*opts, nil, raw)
			} else {
				// "Started", not "ran": the server answers once the run has begun,
				// because a handler may take the full async job allowance and the
				// request is not held open for it.
				output.PrintMessage("Schedule started. Watch the jobs panel, or re-read `mr plugin schedules` for the recorded outcome.")
			}
			return nil
		},
	}
}

func newPluginSettingsCmd(c *client.Client, opts *output.Options) *cobra.Command {
	help := helptext.Load(pluginsHelpFS, "plugins_help/plugin_settings.md")
	var data string

	cmd := &cobra.Command{
		Use:         "settings <name>",
		Short:       "Update plugin settings (pass JSON via --data)",
		Long:        help.Long,
		Example:     help.Example,
		Annotations: help.Annotations,
		Args:        cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Server reads name from query or form, then decodes body as settings map
			q := url.Values{}
			q.Set("name", args[0])

			var settings map[string]any
			if err := json.Unmarshal([]byte(data), &settings); err != nil {
				return err
			}

			var raw json.RawMessage
			if err := c.Post("/v1/plugin/settings", q, settings, &raw); err != nil {
				return err
			}

			if opts.JSON {
				output.PrintSingle(*opts, nil, raw)
			} else {
				output.PrintMessage("Plugin settings updated successfully.")
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&data, "data", "{}", "Plugin settings as JSON (required)")
	cmd.MarkFlagRequired("data")

	return cmd
}

func newPluginPurgeDataCmd(c *client.Client, opts *output.Options) *cobra.Command {
	help := helptext.Load(pluginsHelpFS, "plugins_help/plugin_purge_data.md")
	return &cobra.Command{
		Use:         "purge-data <name>",
		Short:       "Purge all data for a plugin",
		Long:        help.Long,
		Example:     help.Example,
		Annotations: help.Annotations,
		Args:        cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			formData := url.Values{}
			formData.Set("name", args[0])

			var raw json.RawMessage
			if err := c.PostForm("/v1/plugin/purge-data", nil, formData, &raw); err != nil {
				return err
			}

			if opts.JSON {
				output.PrintSingle(*opts, nil, raw)
			} else {
				output.PrintMessage("Plugin data purged successfully.")
			}
			return nil
		},
	}
}

func newPluginInstallCmd(c *client.Client, opts *output.Options) *cobra.Command {
	help := helptext.Load(pluginsHelpFS, "plugins_help/plugin_install.md")
	var ref, subdir string
	cmd := &cobra.Command{
		Use:         "install <repository-url>",
		Short:       "Install a plugin from a git repository",
		Long:        help.Long,
		Example:     help.Example,
		Annotations: help.Annotations,
		Args:        cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			formData := url.Values{}
			formData.Set("url", args[0])
			formData.Set("ref", ref)
			formData.Set("subdir", subdir)
			var raw json.RawMessage
			if err := c.PostForm("/v1/plugin/install", nil, formData, &raw); err != nil {
				return err
			}
			if opts.JSON {
				output.PrintSingle(*opts, nil, raw)
				return nil
			}
			var res struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			}
			_ = json.Unmarshal(raw, &res)
			output.PrintMessage("Installed " + res.Name + " v" + res.Version + " (disabled). Enable it with: mr plugin enable " + res.Name)
			return nil
		},
	}
	cmd.Flags().StringVar(&ref, "ref", "", "Branch, tag or full commit id (default: the repository's default branch)")
	cmd.Flags().StringVar(&subdir, "subdir", "", "Folder of plugin.lua inside the repository (default: its root)")
	return cmd
}

func newPluginCheckUpdatesCmd(c *client.Client, opts *output.Options) *cobra.Command {
	help := helptext.Load(pluginsHelpFS, "plugins_help/plugin_check_updates.md")
	return &cobra.Command{
		Use:         "check-updates [name]",
		Short:       "Check git-installed plugins for newer versions",
		Long:        help.Long,
		Example:     help.Example,
		Annotations: help.Annotations,
		Args:        cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			formData := url.Values{}
			if len(args) == 1 {
				formData.Set("name", args[0])
			}
			var raw json.RawMessage
			if err := c.PostForm("/v1/plugin/check-updates", nil, formData, &raw); err != nil {
				return err
			}
			if opts.JSON {
				output.PrintSingle(*opts, nil, raw)
				return nil
			}
			var res struct {
				Plugins []struct {
					Name            string `json:"name"`
					UpdateAvailable bool   `json:"updateAvailable"`
					Source          struct {
						InstalledVersion string `json:"installedVersion"`
						LastError        string `json:"lastError"`
					} `json:"source"`
					Candidate struct {
						Version string `json:"version"`
					} `json:"candidate"`
				} `json:"plugins"`
			}
			_ = json.Unmarshal(raw, &res)
			if len(res.Plugins) == 0 {
				output.PrintMessage("No plugins were installed from git.")
				return nil
			}
			for _, p := range res.Plugins {
				switch {
				case p.Source.LastError != "":
					fmt.Fprintf(cmd.OutOrStdout(), "%s v%s: check failed: %s\n", p.Name, p.Source.InstalledVersion, p.Source.LastError)
				case p.UpdateAvailable:
					fmt.Fprintf(cmd.OutOrStdout(), "%s v%s: update available: v%s\n", p.Name, p.Source.InstalledVersion, p.Candidate.Version)
				default:
					fmt.Fprintf(cmd.OutOrStdout(), "%s v%s: up to date\n", p.Name, p.Source.InstalledVersion)
				}
			}
			return nil
		},
	}
}

func newPluginUpdateCmd(c *client.Client, opts *output.Options) *cobra.Command {
	help := helptext.Load(pluginsHelpFS, "plugins_help/plugin_update.md")
	var commit, approval string
	var confirmPermissions, confirmCommands bool
	cmd := &cobra.Command{
		Use:         "update <name>",
		Short:       "Apply the available update of a git-installed plugin",
		Long:        help.Long,
		Example:     help.Example,
		Annotations: help.Annotations,
		Args:        cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			formData := url.Values{}
			formData.Set("name", args[0])
			formData.Set("commit", commit)
			formData.Set("approval", approval)
			if confirmPermissions {
				formData.Set("confirm_permissions", "1")
			}
			if confirmCommands {
				formData.Set("confirm_commands", "1")
			}
			var raw json.RawMessage
			if err := c.PostForm("/v1/plugin/update", nil, formData, &raw); err != nil {
				var apiErr *client.APIError
				if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict {
					var refusal struct {
						Commit           string `json:"commit"`
						Approval         string `json:"approval"`
						Version          string `json:"version"`
						NeedsPermissions bool   `json:"requiresPermissionApproval"`
						NeedsCommands    bool   `json:"requiresCommandConfirmation"`
						NewPermissions   struct {
							Description string `json:"description"`
						} `json:"newPermissions"`
						Commands []struct {
							Name           string   `json:"name"`
							Argv           string   `json:"argv"`
							TimeoutSeconds int64    `json:"timeoutSeconds"`
							Inputs         []string `json:"inputs"`
						} `json:"commands"`
					}
					if json.Unmarshal(apiErr.Body, &refusal) == nil && (refusal.NeedsPermissions || refusal.NeedsCommands) {
						cmd.PrintErrf("v%s asks for more than was approved: %s\n", refusal.Version, refusal.NewPermissions.Description)
						for _, command := range refusal.Commands {
							cmd.PrintErrf("  command %s: %s (timeout %d seconds)\n", command.Name, command.Argv, command.TimeoutSeconds)
							if len(command.Inputs) > 0 {
								cmd.PrintErrf("    input files: %s (contents are not shown and are not reviewable; they stay in the private run folder until it is swept unless the plugin discards them)\n", strings.Join(command.Inputs, ", "))
							}
						}
						flags := " --confirm-permissions"
						if !refusal.NeedsPermissions {
							flags = ""
						}
						if refusal.NeedsCommands {
							flags += " --confirm-commands"
						}
						cmd.PrintErrf("Review it, then re-run: mr plugin update %s --commit %s --approval %s%s\n", args[0], refusal.Commit, refusal.Approval, flags)
					}
				}
				return err
			}
			if opts.JSON {
				output.PrintSingle(*opts, nil, raw)
				return nil
			}
			var res struct {
				Update struct {
					Version  string `json:"version"`
					Previous string `json:"previousVersion"`
					Enabled  bool   `json:"enabled"`
					Warning  string `json:"warning"`
				} `json:"update"`
			}
			_ = json.Unmarshal(raw, &res)
			state := "disabled"
			if res.Update.Enabled {
				state = "running"
			}
			output.PrintMessage("Updated " + args[0] + " from v" + res.Update.Previous + " to v" + res.Update.Version + " (" + state + ").")
			if res.Update.Warning != "" {
				cmd.PrintErrln("Warning: " + res.Update.Warning)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&commit, "commit", "", "Commit of the update you reviewed; required with --confirm-permissions or --confirm-commands")
	cmd.Flags().StringVar(&approval, "approval", "", "Approval token the refusal printed for what you reviewed; required with --confirm-permissions or --confirm-commands")
	cmd.Flags().BoolVar(&confirmPermissions, "confirm-permissions", false, "Approve the new permissions the update asks for")
	cmd.Flags().BoolVar(&confirmCommands, "confirm-commands", false, "Acknowledge new or changed commands the update declares")
	return cmd
}

func newPluginUninstallCmd(c *client.Client, opts *output.Options) *cobra.Command {
	help := helptext.Load(pluginsHelpFS, "plugins_help/plugin_uninstall.md")
	var purge bool
	cmd := &cobra.Command{
		Use:         "uninstall <name>",
		Short:       "Uninstall a disabled git-installed plugin",
		Long:        help.Long,
		Example:     help.Example,
		Annotations: help.Annotations,
		Args:        cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			formData := url.Values{}
			formData.Set("name", args[0])
			if purge {
				formData.Set("purge", "1")
			}
			var raw json.RawMessage
			if err := c.PostForm("/v1/plugin/uninstall", nil, formData, &raw); err != nil {
				return err
			}
			if opts.JSON {
				output.PrintSingle(*opts, nil, raw)
			} else {
				output.PrintMessage("Plugin uninstalled.")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&purge, "purge", false, "Also delete the plugin's settings, consent record and stored data")
	return cmd
}

// NewPluginsCmd returns the plural "plugins" command with list subcommand.
func NewPluginsCmd(c *client.Client, opts *output.Options) *cobra.Command {
	help := helptext.Load(pluginsHelpFS, "plugins_help/plugins.md")
	pluginsCmd := &cobra.Command{
		Use:         "plugins",
		Short:       "List installed plugins",
		Long:        help.Long,
		Annotations: help.Annotations,
	}

	pluginsCmd.AddCommand(newPluginsListCmd(c, opts))

	return pluginsCmd
}

func newPluginsListCmd(c *client.Client, _ *output.Options) *cobra.Command {
	help := helptext.Load(pluginsHelpFS, "plugins_help/plugins_list.md")
	return &cobra.Command{
		Use:         "list",
		Short:       "List plugins and management info",
		Long:        help.Long,
		Example:     help.Example,
		Annotations: help.Annotations,
		RunE: func(cmd *cobra.Command, args []string) error {
			var raw json.RawMessage
			if err := c.Get("/v1/plugins/manage", nil, &raw); err != nil {
				return err
			}

			// Plugin management info has variable shape; always print as JSON
			output.PrintRawJSON(raw)
			return nil
		},
	}
}
