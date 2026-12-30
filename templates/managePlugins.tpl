{% extends "/layouts/base.tpl" %}

{% block head %}
    <title>Manage Plugins - mahresources</title>
{% endblock %}

{% block body %}
<div class="content-wrap">
    {% if docsLinksEnabled %}
    <p class="mb-4 text-sm text-stone-500">
        <a href="{{ docsURL("features/plugin-system") }}" target="_blank" rel="noopener" class="text-amber-700 hover:text-amber-900 underline">Plugin system docs</a>
    </p>
    {% endif %}
    <p class="mb-4 text-sm">
        <a href="/admin/plugin-command-runs" class="text-amber-700 underline decoration-amber-300 hover:decoration-amber-700 rounded focus:outline-hidden focus:ring-2 focus:ring-amber-600">Plugin command history</a>
    </p>

    {# A manual run is asynchronous, so the table below still says "never run" #}
    {# when this page comes back. Without this the button looks inert. #}
    {# role=status rather than alert: it is a confirmation, not a problem. #}
    {% if scheduleStarted %}
    <p role="status" class="mb-4 rounded-md border border-amber-300 bg-amber-50 px-4 py-2 text-sm text-amber-900" data-testid="plugin-schedule-started">
        Started <span class="font-mono">{{ scheduleStarted }}</span>. It runs in the background &mdash; watch the jobs panel for progress, and reload this page to see the outcome recorded.
    </p>
    {% endif %}

    {% if commandConfirmation %}
    <section class="mb-4 rounded-md border-2 border-red-400 bg-red-50 p-4 text-red-950"
             role="alert" data-testid="plugin-command-confirmation-{{ commandConfirmation.Name }}">
        <h2 class="text-lg font-semibold">Confirm command execution for {{ commandConfirmation.Name }}</h2>
        <p class="mt-2 text-sm">
            This plugin can run the following commands on the server as the server service account.
            Executable basenames are searched only in the operator-configured plugin-command path.
            These processes are not sandboxed, have unrestricted networking including private and
            loopback addresses, and can read anything the OS account can read, including sibling plugin exchange folders.
            Plugin-supplied parameter values may be interpreted as flags or otherwise alter program behavior,
            and the executable may itself be an interpreter that executes scripts or code.
            Importing command output additionally requires separate
            <span class="font-mono">db:write</span> consent.
        </p>
        <ul class="mt-3 list-disc space-y-2 pl-5" data-testid="plugin-command-confirmation-list-{{ commandConfirmation.Name }}">
            {% for command in commandConfirmation.Commands %}
            <li>
                <span class="font-semibold">{{ command.Name }}</span>
                <code class="block break-all font-mono text-xs">{{ command.DisplayArgv }}</code>
                <span class="text-xs">Timeout: {{ command.TimeoutSeconds }} seconds</span>
                {% if command.Inputs %}
                <span class="block text-xs" data-testid="plugin-command-confirmation-inputs-{{ command.Name }}">Input files: {% for input in command.Inputs %}{{ input }}{% if not forloop.Last %}, {% endif %}{% endfor %} &mdash; contents are not shown and are not reviewable; they stay in the private run folder until it is swept unless the plugin discards them.</span>
                {% endif %}
            </li>
            {% endfor %}
        </ul>
        <form method="POST" action="/v1/plugin/enable" class="mt-4">
            <input type="hidden" name="name" value="{{ commandConfirmation.Name }}">
            <input type="hidden" name="confirm_commands" value="1">
            <input type="hidden" name="commands_fingerprint" value="{{ commandConfirmation.CommandsFingerprint }}">
            <input type="hidden" name="grants_fingerprint" value="{{ commandConfirmation.GrantsFingerprint }}">
            <input type="hidden" name="optional" value="">
            {% if commandConfirmationOptional %}
            <fieldset class="mb-4 text-sm" data-testid="plugin-command-confirmation-optional-{{ commandConfirmation.Name }}">
                <legend class="font-semibold">Optional: untick what the plugin should do without</legend>
                {% for capability in commandConfirmationOptional %}
                <label class="mt-1 flex items-start gap-2">
                    <input type="checkbox" name="optional" value="{{ capability.Name }}" class="mt-1 shrink-0"{% if capability.Ticked %} checked{% endif %}>
                    <span>{{ capability.Label }}</span>
                </label>
                {% endfor %}
            </fieldset>
            {% endif %}
            <button type="submit"
                    class="inline-flex justify-center rounded-md border border-transparent bg-red-700 px-4 py-2 font-mono text-sm font-medium text-white shadow-sm hover:bg-red-800 focus:outline-hidden focus:ring-2 focus:ring-red-600 focus:ring-offset-2">
                Confirm and enable
            </button>
        </form>
    </section>
    {% endif %}

    {% if gitInstallShown %}
    <section class="card mb-4" aria-labelledby="plugin-git-install-heading" data-testid="plugin-git-install">
        <div class="card-body">
            <div class="flex flex-wrap items-start justify-between gap-4">
                <h2 id="plugin-git-install-heading" class="text-lg font-semibold">Install from git</h2>
                {% if gitInstallAvailable and gitSourceCount %}
                <form method="POST" action="/v1/plugin/check-updates"
                      x-data="pluginGitAction()" @submit.prevent="submit"
                      data-busy-label="Checking for updates&hellip;"
                      class="flex flex-wrap items-center gap-2">
                    <button type="submit" :disabled="busy" :aria-busy="busy.toString()"
                            class="inline-flex justify-center py-2 px-4 border border-stone-300 shadow-sm text-sm font-medium font-mono rounded-md text-stone-700 bg-white hover:bg-stone-50 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600"
                            data-testid="plugin-check-updates-all">
                        Check all for updates
                    </button>
                    <span role="status" class="text-sm text-stone-600" x-text="status"></span>
                    <span role="alert" class="text-sm text-red-700" x-text="error"></span>
                </form>
                {% endif %}
            </div>
            {% if gitInstallAvailable %}
            <form method="POST" action="/v1/plugin/install"
                  x-data="pluginGitAction()" @submit.prevent="submit"
                  data-busy-label="Fetching and checking the plugin&hellip;"
                  data-done-label="Installed. Reloading&hellip;"
                  class="mt-3 grid gap-3 md:grid-cols-[3fr_2fr_2fr_auto] md:items-end"
                  data-testid="plugin-git-install-form">
                <div>
                    <label for="plugin-git-url" class="form-label font-mono">Repository URL</label>
                    <input id="plugin-git-url" name="url" type="text" inputmode="url" required aria-required="true"
                           autocomplete="off" spellcheck="false"
                           placeholder="https://github.com/owner/plugin.git"
                           aria-describedby="plugin-git-help"
                           class="form-input w-full" data-testid="plugin-git-url">
                </div>
                <div>
                    <label for="plugin-git-ref" class="form-label font-mono">Branch or tag</label>
                    <input id="plugin-git-ref" name="ref" type="text" autocomplete="off" spellcheck="false"
                           placeholder="default branch" aria-describedby="plugin-git-help"
                           class="form-input w-full" data-testid="plugin-git-ref">
                </div>
                <div>
                    <label for="plugin-git-subdir" class="form-label font-mono">Folder</label>
                    <input id="plugin-git-subdir" name="subdir" type="text" autocomplete="off" spellcheck="false"
                           placeholder="repository root" aria-describedby="plugin-git-help"
                           class="form-input w-full" data-testid="plugin-git-subdir">
                </div>
                <button type="submit" :disabled="busy" :aria-busy="busy.toString()"
                        class="inline-flex justify-center py-2 px-4 border border-transparent shadow-sm text-sm font-medium font-mono rounded-md text-white bg-amber-700 hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600"
                        data-testid="plugin-git-install-submit">
                    Install
                </button>
                <div class="md:col-span-4">
                    <p id="plugin-git-help" class="text-xs text-stone-600">
                        Allowed URL schemes: <span class="font-mono">{{ gitSchemes }}</span>.
                        A branch is followed to its newest commit, a version tag such as <span class="font-mono">v1.2.0</span> to newer version tags, and a full commit id stays pinned. Leave it empty for the default branch, and the folder empty when <span class="font-mono">plugin.lua</span> is at the repository root.
                        The plugin is installed disabled; enabling it shows what it will be granted.
                    </p>
                    <p role="status" class="mt-1 text-sm text-stone-600" x-text="status" data-testid="plugin-git-install-status"></p>
                    <p role="alert" class="mt-1 text-sm text-red-700" x-text="error" data-testid="plugin-git-install-error"></p>
                </div>
            </form>
            {% else %}
            <p class="mt-2 text-sm text-stone-600" data-testid="plugin-git-unavailable">
                Installing plugins from git is not available on this server: {{ gitUnavailableReason }}.
            </p>
            {% endif %}
        </div>
    </section>
    {% endif %}

    {% if not plugins %}
    <p class="text-stone-500 italic">No plugins discovered. Place plugin directories in the plugins folder.</p>
    {% endif %}

    {% for plugin in plugins %}
    <div class="card mb-4" id="plugin-card-{{ plugin.Name }}" data-testid="plugin-card-{{ plugin.Name }}">
        <div class="card-header">
            <div class="flex items-start justify-between gap-4 w-full">
                <div class="min-w-0">
                    <div class="flex items-center flex-wrap gap-2">
                        <h2 class="text-lg font-semibold">{{ plugin.Name }}</h2>
                        <span class="card-badge">v{{ plugin.Version }}</span>
                        {% if plugin.Enabled %}
                        <span class="card-badge card-badge--relation">Enabled</span>
                        {% endif %}
                        {% if plugin.Update %}
                        <span class="card-badge card-badge--relation" data-testid="plugin-update-badge-{{ plugin.Name }}">Update available</span>
                        {% endif %}
                        {% if plugin.AllowScopedPrincipals %}
                        <span class="card-badge" data-testid="plugin-scoped-badge-{{ plugin.Name }}">Open to limited users</span>
                        {% endif %}
                        {% if plugin.Legacy %}
                        {# The badge says it in words, not only in red: no manifest means the full plugin surface. #}
                        <span class="card-badge card-badge--danger" data-testid="plugin-legacy-badge-{{ plugin.Name }}">No manifest &mdash; full access</span>
                        {% endif %}
                    </div>
                    {% if plugin.Description %}
                    <p class="text-sm text-stone-600 mt-1 whitespace-pre-line">{{ plugin.Description }}</p>
                    {% endif %}
                    {% if plugin.HasDocs %}
                    <a href="/plugins/{{ plugin.Name }}/docs" class="text-sm text-amber-700 hover:underline mt-1 inline-block" data-testid="plugin-docs-{{ plugin.Name }}">View documentation</a>
                    {% endif %}
                </div>
                <div class="flex gap-2 shrink-0">
                    <form method="POST" id="plugin-toggle-form-{{ plugin.Name }}"
                          action="{% if plugin.Enabled %}/v1/plugin/disable{% else %}/v1/plugin/enable{% endif %}">
                        <input type="hidden" name="name" value="{{ plugin.Name }}">
                        {# "optional" is sent once without a value: the boxes in the Access section belong to this form, and a browser says nothing about an unticked one. #}
                        {% if not plugin.Enabled %}<input type="hidden" name="grants_fingerprint" value="{{ plugin.GrantsFingerprint }}">
                        <input type="hidden" name="optional" value="">{% endif %}
                        <button type="submit"
                                class="inline-flex justify-center py-2 px-4 border shadow-sm text-sm font-medium font-mono rounded-md focus:outline-hidden focus:ring-2 focus:ring-offset-2 {% if plugin.Enabled %}border-stone-300 text-stone-700 bg-white hover:bg-stone-50 focus:ring-amber-600{% else %}border-transparent text-white bg-amber-700 hover:bg-amber-800 focus:ring-amber-600{% endif %}"
                                data-testid="plugin-toggle-{{ plugin.Name }}">
                            {% if plugin.Enabled %}Disable{% else %}Enable{% endif %}
                        </button>
                    </form>
                    {% if plugin.Enabled %}
                    {# Who may reach the plugin, which is a different question from what it may do. #}
                    <form method="POST" action="/v1/plugin/scopedAccess">
                        <input type="hidden" name="name" value="{{ plugin.Name }}">
                        <input type="hidden" name="allowed" value="{% if plugin.AllowScopedPrincipals %}0{% else %}1{% endif %}">
                        <button type="submit"
                                class="inline-flex justify-center py-2 px-4 border shadow-sm text-sm font-medium font-mono rounded-md focus:outline-hidden focus:ring-2 focus:ring-offset-2 border-stone-300 text-stone-700 bg-white hover:bg-stone-50 focus:ring-amber-600"
                                data-testid="plugin-scoped-access-{{ plugin.Name }}"
                                title="Group-limited users and guests are refused this plugin's pages, endpoints and shortcodes unless this is on. It does not widen what the plugin may do on their behalf.">
                            {% if plugin.AllowScopedPrincipals %}Hide from limited users{% else %}Allow limited users{% endif %}
                        </button>
                    </form>
                    {% endif %}
                    {% if not plugin.Enabled %}
                    <form method="POST" action="/v1/plugin/purge-data"
                          x-data="confirmAction()" x-bind="events"
                          data-confirm-message="Purge all stored data for {{ plugin.Name }}? This cannot be undone.">
                        <input type="hidden" name="name" value="{{ plugin.Name }}">
                        <button type="submit"
                                class="inline-flex justify-center py-2 px-4 border border-transparent shadow-sm text-sm font-medium font-mono rounded-md text-white bg-red-700 hover:bg-red-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-red-600"
                                data-testid="plugin-purge-{{ plugin.Name }}">
                            Purge Data
                        </button>
                    </form>
                    {% endif %}
                </div>
            </div>
        </div>

        {% if plugin.Source %}
        <div class="card-body border-t border-stone-200 pt-3" data-testid="plugin-source-{{ plugin.Name }}">
            {% if plugin.MissingSettings %}
            <p role="alert" class="mb-3 rounded-md border border-amber-300 bg-amber-50 p-3 text-sm text-amber-900"
               data-testid="plugin-missing-settings-{{ plugin.Name }}">
                <strong class="font-semibold">{{ plugin.Name }} is disabled.</strong>
                Fill in {{ plugin.MissingSettings|join:", " }} and save the settings before enabling it.
            </p>
            {% endif %}
            <div class="flex flex-wrap items-start justify-between gap-2">
                <h3 class="text-sm font-semibold mb-2 text-stone-700 font-mono">Source</h3>
                <div class="flex flex-wrap items-center gap-2">
                    {% if gitInstallAvailable %}
                    <form method="POST" action="/v1/plugin/check-updates"
                          x-data="pluginGitAction()" @submit.prevent="submit"
                          data-busy-label="Checking&hellip;" class="flex flex-wrap items-center gap-2">
                        <input type="hidden" name="name" value="{{ plugin.Name }}">
                        <button type="submit" :disabled="busy" :aria-busy="busy.toString()"
                                class="inline-flex justify-center py-1 px-3 border border-stone-300 shadow-sm text-sm font-medium font-mono rounded-md text-stone-700 bg-white hover:bg-stone-50 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600"
                                aria-label="Check {{ plugin.Name }} for updates"
                                data-testid="plugin-check-updates-{{ plugin.Name }}">
                            Check for updates
                        </button>
                        <span role="status" class="text-sm text-stone-600" x-text="status"></span>
                        <span role="alert" class="text-sm text-red-700" x-text="error"></span>
                    </form>
                    {% endif %}
                    {% if not plugin.Enabled %}
                    <form method="POST" action="/v1/plugin/uninstall"
                          x-data="confirmAction()" x-bind="events"
                          data-confirm-message="Uninstall {{ plugin.Name }}? Its files are deleted. Its settings and stored data are kept unless you tick the box beside the button."
                          class="flex flex-wrap items-center gap-2">
                        <input type="hidden" name="name" value="{{ plugin.Name }}">
                        <label class="inline-flex items-center gap-1 text-sm text-stone-700">
                            <input type="checkbox" name="purge" value="1" class="form-checkbox" data-testid="plugin-uninstall-purge-{{ plugin.Name }}">
                            Also delete its settings and data
                        </label>
                        <button type="submit"
                                class="inline-flex justify-center py-1 px-3 border border-transparent shadow-sm text-sm font-medium font-mono rounded-md text-white bg-red-700 hover:bg-red-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-red-600"
                                data-testid="plugin-uninstall-{{ plugin.Name }}">
                            Uninstall
                        </button>
                    </form>
                    {% endif %}
                </div>
            </div>
            <dl class="grid gap-x-4 gap-y-1 text-sm text-stone-700 sm:grid-cols-[auto_1fr]">
                <dt class="font-semibold text-stone-800">Repository</dt>
                <dd class="break-all font-mono text-xs" data-testid="plugin-source-url-{{ plugin.Name }}">{{ plugin.Source.RepoURL }}{% if plugin.Source.Subdir %} &middot; {{ plugin.Source.Subdir }}{% endif %}</dd>
                <dt class="font-semibold text-stone-800">Follows</dt>
                <dd data-testid="plugin-source-track-{{ plugin.Name }}">
                    {% if plugin.Source.TrackKind == "branch" %}the newest commit on branch <span class="font-mono">{{ plugin.Source.Ref }}</span>
                    {% elif plugin.FollowsVersionTags %}tag <span class="font-mono">{{ plugin.Source.Ref }}</span> and newer version tags
                    {% elif plugin.Source.TrackKind == "tag" %}the newest commit on tag <span class="font-mono">{{ plugin.Source.Ref }}</span>
                    {% else %}nothing: pinned to commit <span class="font-mono">{{ plugin.Source.Ref|slice:":12" }}</span>, so it is never offered an update{% endif %}
                </dd>
                <dt class="font-semibold text-stone-800">Installed</dt>
                <dd data-testid="plugin-source-installed-{{ plugin.Name }}">v{{ plugin.Source.InstalledVersion }} at commit <span class="font-mono">{{ plugin.Source.InstalledCommit|slice:":12" }}</span>, {{ plugin.Source.InstalledAt|date:"2006-01-02 15:04" }}</dd>
                <dt class="font-semibold text-stone-800">Last checked</dt>
                <dd data-testid="plugin-source-checked-{{ plugin.Name }}">{% if plugin.SourceLastChecked %}{{ plugin.SourceLastChecked }}{% else %}not yet{% endif %}</dd>
                {% if plugin.Source.LastError %}
                <dt class="font-semibold text-red-800">Last check failed</dt>
                <dd class="text-red-800" data-testid="plugin-source-error-{{ plugin.Name }}">{{ plugin.Source.LastError }}</dd>
                {% endif %}
            </dl>

            {% if plugin.Update %}
            {% with update=plugin.Update %}
            <div class="mt-3 rounded-md border-2 {% if plugin.Enabled and (update.NeedsPermissions or update.NeedsCommands) %}border-red-400 bg-red-50 text-red-950{% else %}border-amber-400 bg-amber-50 text-stone-900{% endif %} p-3"
                 role="group" aria-labelledby="plugin-update-heading-{{ plugin.Name }}"
                 data-testid="plugin-update-{{ plugin.Name }}">
                <h4 id="plugin-update-heading-{{ plugin.Name }}" class="font-semibold">
                    Update available: v{{ update.Version }}
                    <span class="font-normal text-sm">({% if update.Ref and update.Ref != plugin.Source.Ref %}<span class="font-mono">{{ update.Ref }}</span>, {% endif %}commit <span class="font-mono">{{ update.Commit|slice:":12" }}</span>)</span>
                </h4>
                {% if update.Error %}
                <p class="mt-1 text-sm">{{ update.Error }}</p>
                {% elif plugin.Enabled and (update.NeedsPermissions or update.NeedsCommands) %}
                <p class="mt-1 text-sm" data-testid="plugin-update-permissions-{{ plugin.Name }}">
                    This version asks for more than you approved when you enabled the plugin.
                    It stays on v{{ plugin.Version }} until you approve:
                </p>
                <ul class="mt-2 list-disc space-y-1 pl-5 text-sm" data-testid="plugin-update-delta-{{ plugin.Name }}">
                    {% if update.Delta.LostManifest %}
                    <li>It no longer declares a manifest, so it asks for the full plugin surface: every capability, and requests to any public host.</li>
                    {% endif %}
                    {% for capability in update.Delta.NewCapabilities %}
                    <li data-testid="plugin-update-capability-{{ plugin.Name }}-{{ capability }}">{{ capabilityLabels|lookup:capability|default:capability }} <span class="font-mono text-xs">({{ capability }})</span></li>
                    {% endfor %}
                    {% if update.Delta.NetworkWidened %}
                    <li>It drops its network allowlist, so it may reach <strong class="font-semibold">any public host</strong>.</li>
                    {% endif %}
                    {% for host in update.Delta.NewNetwork %}
                    <li>Connect to <span class="font-mono text-xs">{{ host }}</span></li>
                    {% endfor %}
                    {% if update.Delta.PrivateHosts %}
                    <li><strong class="font-semibold">Reach private network addresses</strong>, including services running on this machine.</li>
                    {% endif %}
                    {% if update.Delta.APIVersionRaised %}
                    <li>A newer plugin API version.</li>
                    {% endif %}
                </ul>
                {% if update.NeedsCommands %}
                <div class="mt-2 text-sm" data-testid="plugin-update-commands-{{ plugin.Name }}">
                    <p>
                        The new version declares new or changed commands. It can run the following commands on the server as the server service account.
                        Executable basenames are searched only in the operator-configured plugin-command path.
                        These processes are not sandboxed, have unrestricted networking including private and
                        loopback addresses, and can read anything the OS account can read, including sibling plugin exchange folders.
                        Plugin-supplied parameter values may be interpreted as flags or otherwise alter program behavior,
                        and the executable may itself be an interpreter that executes scripts or code.
                        Importing command output additionally requires separate
                        <span class="font-mono">db:write</span> consent.
                    </p>
                    <ul class="mt-1 list-disc space-y-2 pl-5">
                        {% for command in update.Commands %}
                        <li>
                            <span class="font-semibold">{{ command.Name }}</span>
                            <code class="block break-all font-mono text-xs">{{ command.DisplayArgv }}</code>
                            <span class="text-xs">Timeout: {{ command.TimeoutSeconds }} seconds</span>
                            {% if command.Inputs %}
                            <span class="block text-xs" data-testid="plugin-update-command-inputs-{{ command.Name }}">Input files: {% for input in command.Inputs %}{{ input }}{% if not forloop.Last %}, {% endif %}{% endfor %} &mdash; contents are not shown and are not reviewable; they stay in the private run folder until it is swept unless the plugin discards them.</span>
                            {% endif %}
                        </li>
                        {% endfor %}
                    </ul>
                </div>
                {% endif %}
                {% elif plugin.Enabled %}
                <p class="mt-1 text-sm">It asks for nothing beyond what the plugin already has. Updating replaces v{{ plugin.Version }} and restarts the plugin unless it needs new settings.</p>
                {% else %}
                <p class="mt-1 text-sm">The plugin is disabled, so updating only replaces its files. Enabling it afterwards shows what it will be granted.</p>
                {% endif %}
                {% if not update.Error and update.Delta.NewOptional %}
                <div class="mt-2 text-sm" data-testid="plugin-update-optional-{{ plugin.Name }}">
                    <p>It could also use the following. The update leaves it withheld; you decide about it under Access.</p>
                    <ul class="mt-1 list-disc space-y-1 pl-5">
                        {% for capability in update.Delta.NewOptional %}
                        <li>{{ capabilityLabels|lookup:capability|default:capability }} <span class="font-mono text-xs">({{ capability }})</span></li>
                        {% endfor %}
                    </ul>
                </div>
                {% endif %}

                {% if gitInstallAvailable %}
                <form method="POST" action="/v1/plugin/update"
                      x-data="pluginGitAction()" @submit.prevent="submit"
                      data-busy-label="Updating {{ plugin.Name }}&hellip;"
                      data-done-label="Updated. Reloading&hellip;"
                      class="mt-3 flex flex-wrap items-center gap-2">
                    <input type="hidden" name="name" value="{{ plugin.Name }}">
                    <input type="hidden" name="commit" value="{{ update.Commit }}">
                    {% if plugin.Enabled and (update.NeedsPermissions or update.NeedsCommands) %}<input type="hidden" name="approval" value="{{ update.Approval }}">{% endif %}
                    {% if plugin.Enabled and update.NeedsPermissions %}<input type="hidden" name="confirm_permissions" value="1">{% endif %}
                    {% if plugin.Enabled and update.NeedsCommands %}<input type="hidden" name="confirm_commands" value="1">{% endif %}
                    <button type="submit" :disabled="busy" :aria-busy="busy.toString()"
                            class="inline-flex justify-center py-2 px-4 border border-transparent shadow-sm text-sm font-medium font-mono rounded-md text-white {% if plugin.Enabled and (update.NeedsPermissions or update.NeedsCommands) %}bg-red-700 hover:bg-red-800 focus:ring-red-600{% else %}bg-amber-700 hover:bg-amber-800 focus:ring-amber-600{% endif %} focus:outline-hidden focus:ring-2 focus:ring-offset-2"
                            data-testid="plugin-update-submit-{{ plugin.Name }}">
                        {% if plugin.Enabled and (update.NeedsPermissions or update.NeedsCommands) %}Approve and update to v{{ update.Version }}{% else %}Update to v{{ update.Version }}{% endif %}
                    </button>
                    <span role="status" class="text-sm" x-text="status" data-testid="plugin-update-status-{{ plugin.Name }}"></span>
                    <span role="alert" class="text-sm text-red-700" x-text="error" data-testid="plugin-update-error-{{ plugin.Name }}"></span>
                </form>
                {% endif %}
            </div>
            {% endwith %}
            {% endif %}
        </div>
        {% endif %}

        {# Access: what the plugin is granted, always rendered, so enabling is an informed decision. #}
        <div class="card-body border-t border-stone-200 pt-3" data-testid="plugin-access-{{ plugin.Name }}">
            <h3 class="text-sm font-semibold mb-2 text-stone-700 font-mono">Access</h3>

            {% if plugin.Legacy %}
            <p class="mb-3 rounded-md bg-red-50 border border-red-200 p-3 text-sm text-red-800"
               data-testid="plugin-legacy-warning-{{ plugin.Name }}">
                <span aria-hidden="true">&#9888;</span>
                <strong class="font-semibold">Warning: this plugin declares no manifest.</strong>
                It says nothing about what it needs, so nothing but requests to an AI is withheld
                from it: it receives every capability listed below, and it may make outbound
                requests to any public host.
            </p>
            {% endif %}

            {% if plugin.Commands %}
            <div class="mb-3 rounded-md border border-red-300 bg-red-50 p-3 text-sm text-red-900"
                 data-testid="plugin-command-warning-{{ plugin.Name }}">
                <p>
                    <span aria-hidden="true">&#9888;</span>
                    <strong class="font-semibold">This plugin can run commands on the server as the server service account.</strong>
                    Executable basenames are searched only in the operator-configured plugin-command path.
                    The processes are not sandboxed, have unrestricted networking including private and
                    loopback addresses, and can read anything the OS account can read, including sibling plugin exchange folders.
                    Plugin-supplied parameter values may be interpreted as flags or otherwise alter program behavior,
                    and the executable may itself be an interpreter that executes scripts or code.
                    Importing command output additionally requires separate
                    <span class="font-mono">db:write</span> consent.
                </p>
                <ul class="mt-2 list-disc space-y-2 pl-5" data-testid="plugin-command-list-{{ plugin.Name }}">
                    {% for command in plugin.Commands %}
                    <li>
                        <span class="font-semibold">{{ command.Name }}</span>
                        <code class="block break-all font-mono text-xs">{{ command.DisplayArgv }}</code>
                        <span class="text-xs">Timeout: {{ command.TimeoutSeconds }} seconds</span>
                        {% if command.Inputs %}
                        <span class="block text-xs" data-testid="plugin-command-inputs-{{ command.Name }}">Input files: {% for input in command.Inputs %}{{ input }}{% if not forloop.Last %}, {% endif %}{% endfor %} &mdash; contents are not shown and are not reviewable; they stay in the private run folder until it is swept unless the plugin discards them.</span>
                        {% endif %}
                    </li>
                    {% endfor %}
                </ul>
            </div>
            {% endif %}

            {% if plugin.AgentUnavailable %}
            <p class="mb-3 rounded-md border border-amber-300 bg-amber-50 p-3 text-sm text-amber-900"
               data-testid="plugin-agent-unavailable-{{ plugin.Name }}">
                It may prepare requests to an AI, but no AI provider is set up for plugins.
                <a href="/admin/settings#section-ai" class="font-semibold underline">Set one up in the settings</a>
            </p>
            {% endif %}

            <dl class="text-sm text-stone-700 space-y-3">
                <div>
                    <dt class="font-semibold text-stone-800">
                        {% if plugin.Enabled %}This plugin is granted:{% else %}Enabling grants:{% endif %}
                    </dt>
                    <dd class="mt-1">
                        {% if plugin.Capabilities %}
                        <ul class="list-disc pl-5 space-y-1" data-testid="plugin-capabilities-{{ plugin.Name }}">
                            {% for capability in plugin.Capabilities %}
                            <li>{{ plugin.CapabilityLabels|lookup:capability|default:capability }}</li>
                            {% endfor %}
                        </ul>
                        {% else %}
                        <p data-testid="plugin-capabilities-{{ plugin.Name }}">
                            Nothing. This plugin asks for no capabilities, so none of the plugin APIs are installed for it.
                        </p>
                        {% endif %}
                    </dd>
                </div>

                {% if plugin.Optional or plugin.UnknownOptional %}
                <div data-testid="plugin-optional-{{ plugin.Name }}">
                    <dt class="font-semibold text-stone-800" id="plugin-optional-heading-{{ plugin.Name }}">
                        {% if plugin.Enabled %}It works with or without:{% else %}Optional: untick what it should do without{% endif %}
                    </dt>
                    <dd class="mt-1">
                        <ul class="space-y-2" aria-labelledby="plugin-optional-heading-{{ plugin.Name }}">
                            {% for capability in plugin.Optional %}
                            <li data-testid="plugin-optional-{{ plugin.Name }}-{{ capability.Name }}">
                                {% if plugin.Enabled %}
                                <div class="flex flex-wrap items-start justify-between gap-2">
                                    <p class="min-w-0 flex-1 basis-64">
                                        <strong class="font-semibold">{% if capability.State == "allowed" %}Allowed:{% elif capability.State == "included" %}Comes with db:write:{% elif capability.State == "refused" %}Refused:{% else %}Not decided, withheld:{% endif %}</strong>
                                        {{ capability.Label }}
                                    </p>
                                    {% if capability.State != "included" %}
                                    <form method="POST" action="/v1/plugin/enable" class="shrink-0">
                                        <input type="hidden" name="name" value="{{ plugin.Name }}">
                                        <input type="hidden" name="grants_fingerprint" value="{{ plugin.GrantsFingerprint }}">
                                        <input type="hidden" name="optional" value="">
                                        {% for other in capability.OthersAllowed %}<input type="hidden" name="optional" value="{{ other }}">{% endfor %}
                                        {% if capability.State != "allowed" %}<input type="hidden" name="optional" value="{{ capability.Name }}">{% endif %}
                                        <button type="submit"
                                                class="inline-flex justify-center py-1 px-3 border shadow-sm text-sm font-medium font-mono rounded-md focus:outline-hidden focus:ring-2 focus:ring-offset-2 border-stone-300 text-stone-700 bg-white hover:bg-stone-50 focus:ring-amber-600"
                                                aria-label="{% if capability.State == "allowed" %}Withdraw{% else %}Allow{% endif %} {{ capability.Name }} for {{ plugin.Name }}"
                                                title="The plugin is started again under the new decision."
                                                data-testid="plugin-optional-toggle-{{ plugin.Name }}-{{ capability.Name }}">
                                            {% if capability.State == "allowed" %}Withdraw{% else %}Allow{% endif %}
                                        </button>
                                    </form>
                                    {% endif %}
                                </div>
                                {% else %}
                                <label class="flex items-start gap-2">
                                    <input type="checkbox" name="optional" value="{{ capability.Name }}" form="plugin-toggle-form-{{ plugin.Name }}"
                                           class="mt-1 shrink-0"{% if capability.Ticked %} checked{% endif %}
                                           data-testid="plugin-optional-box-{{ plugin.Name }}-{{ capability.Name }}">
                                    <span>{{ capability.Label }}</span>
                                </label>
                                {% endif %}
                            </li>
                            {% endfor %}
                            {% for name in plugin.UnknownOptional %}
                            <li data-testid="plugin-optional-unknown-{{ plugin.Name }}-{{ name }}">
                                <span class="font-mono text-xs">{{ name }}</span>: not known here. The plugin runs without it.
                            </li>
                            {% endfor %}
                        </ul>
                    </dd>
                </div>
                {% endif %}

                <div>
                    <dt class="font-semibold text-stone-800">Outbound network</dt>
                    <dd class="mt-1" data-testid="plugin-network-{{ plugin.Name }}">
                        {% if plugin.Network %}
                        <p>It may connect only to these hosts:</p>
                        <ul class="list-disc pl-5 space-y-1 font-mono text-xs mt-1">
                            {% for host in plugin.Network %}
                            <li>{{ host }}</li>
                            {% endfor %}
                        </ul>
                        {% else %}
                        <p>
                            No allowlist is declared, so it may reach
                            <strong class="font-semibold">any public host</strong>.
                            Private network addresses stay blocked.
                        </p>
                        {% endif %}
                    </dd>
                </div>

                {% if plugin.AllowPrivateHosts %}
                <div>
                    <dt class="font-semibold text-stone-800">Private network addresses</dt>
                    <dd class="mt-1">
                        <p class="rounded-md bg-red-50 border border-red-200 p-3 text-red-800"
                           data-testid="plugin-private-hosts-{{ plugin.Name }}">
                            <span aria-hidden="true">&#9888;</span>
                            <strong class="font-semibold">Warning:</strong>
                            it may reach private network addresses, including services running on this machine.
                            Only the IP addresses and CIDR blocks listed above lift that block; the host names do not.
                        </p>
                    </dd>
                </div>
                {% endif %}

                {% if plugin.Dependencies %}
                <div>
                    <dt class="font-semibold text-stone-800">Requires these plugins</dt>
                    <dd class="mt-1" data-testid="plugin-dependencies-{{ plugin.Name }}">
                        <ul class="list-disc pl-5 space-y-1 font-mono text-xs">
                            {% for dependency in plugin.Dependencies %}
                            <li>{{ dependency }}</li>
                            {% endfor %}
                        </ul>
                        <p class="text-xs text-stone-500 mt-1">Each one must be enabled first, or enabling this plugin is refused.</p>
                    </dd>
                </div>
                {% endif %}

                {% if not plugin.Legacy %}
                <div>
                    <dt class="font-semibold text-stone-800">Plugin API version</dt>
                    <dd class="mt-1" data-testid="plugin-api-version-{{ plugin.Name }}">{{ plugin.APIVersion }}</dd>
                </div>
                {% endif %}

                {% if plugin.MinAppVersion %}
                <div>
                    <dt class="font-semibold text-stone-800">Minimum app version</dt>
                    <dd class="mt-1" data-testid="plugin-min-app-version-{{ plugin.Name }}">
                        <span class="font-mono text-xs">{{ plugin.MinAppVersion }}</span>
                        <span class="text-stone-500">&mdash; informational only: it is declared and shown here, but never checked or enforced.</span>
                    </dd>
                </div>
                {% endif %}
            </dl>
        </div>

        {% if plugin.Settings %}
        <div class="card-body border-t border-stone-200 pt-3">
            <h3 class="text-sm font-semibold mb-2 text-stone-700 font-mono">Settings</h3>
            <form method="POST" action="/v1/plugin/settings"
                  x-data="pluginSettings('{{ plugin.Name }}')"
                  @submit.prevent="saveSettings"
                  data-testid="plugin-settings-{{ plugin.Name }}">

                {% for setting in plugin.Settings %}
                <div class="mb-3">
                    <label class="form-label font-mono" for="setting-{{ plugin.Name }}-{{ setting.Name }}">
                        {{ setting.Label }}
                        {% if setting.Required %}<span class="text-red-500" title="Required">*</span>{% endif %}
                    </label>

                    {% if setting.Type == "boolean" %}
                    <input type="checkbox"
                           id="setting-{{ plugin.Name }}-{{ setting.Name }}"
                           name="{{ setting.Name }}"
                           {% if plugin.Values %}{% with val=plugin.Values|lookup:setting.Name %}{% if val %}checked{% endif %}{% endwith %}{% elif setting.DefaultValue %}checked{% endif %}
                           class="form-checkbox"
                           data-testid="setting-{{ setting.Name }}">

                    {% elif setting.Type == "select" %}
                    <select id="setting-{{ plugin.Name }}-{{ setting.Name }}"
                            name="{{ setting.Name }}"
                            class="form-input"
                            data-testid="setting-{{ setting.Name }}">
                        {% for option in setting.Options %}
                        <option value="{{ option }}"
                                {% with val=plugin.Values|lookup:setting.Name %}{% if val == option %}selected{% endif %}{% endwith %}>
                            {{ option }}
                        </option>
                        {% endfor %}
                    </select>

                    {% elif setting.Type == "password" %}
                    <input type="password"
                           id="setting-{{ plugin.Name }}-{{ setting.Name }}"
                           name="{{ setting.Name }}"
                           value="{% with val=plugin.Values|lookup:setting.Name %}{{ val }}{% endwith %}"
                           class="form-input"
                           {% if setting.Required %}required aria-required="true"{% endif %}
                           placeholder="{{ setting.Label }}"
                           data-testid="setting-{{ setting.Name }}">

                    {% elif setting.Type == "number" %}
                    <input type="number"
                           id="setting-{{ plugin.Name }}-{{ setting.Name }}"
                           name="{{ setting.Name }}"
                           value="{% if plugin.Values %}{% with val=plugin.Values|lookup:setting.Name %}{{ val }}{% endwith %}{% elif setting.DefaultValue %}{{ setting.DefaultValue }}{% endif %}"
                           class="form-input"
                           step="any"
                           {% if setting.Required %}required aria-required="true"{% endif %}
                           placeholder="{{ setting.Label }}"
                           data-testid="setting-{{ setting.Name }}">

                    {% else %}
                    <input type="text"
                           id="setting-{{ plugin.Name }}-{{ setting.Name }}"
                           name="{{ setting.Name }}"
                           value="{% if plugin.Values %}{% with val=plugin.Values|lookup:setting.Name %}{{ val }}{% endwith %}{% elif setting.DefaultValue %}{{ setting.DefaultValue }}{% endif %}"
                           class="form-input"
                           {% if setting.Required %}required aria-required="true"{% endif %}
                           placeholder="{{ setting.Label }}"
                           data-testid="setting-{{ setting.Name }}">
                    {% endif %}
                </div>
                {% endfor %}

                <button type="submit"
                        class="inline-flex justify-center py-2 px-4 border border-transparent shadow-sm text-sm font-medium font-mono rounded-md text-white bg-amber-700 hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600"
                        data-testid="save-settings-{{ plugin.Name }}">
                    Save Settings
                </button>
                {# Finding 4: the status region stays in the tree and only its text changes. #}
                {# A role="status" that is display:none until the moment it has something to say #}
                {# is the unreliable half of that finding — the app's own announcer #}
                {# (src/utils/ariaLiveRegion.js) inserts the region first and sets the text a task #}
                {# later for exactly this reason. x-show + x-transition did the opposite. #}
                <span role="status" class="text-amber-700 text-sm ml-2" x-text="saved ? 'Saved!' : ''"></span>
                <span x-show="error" x-transition role="alert" class="text-red-700 text-sm ml-2" x-text="error"></span>
            </form>
        </div>
        {% else %}
        <div class="card-body border-t border-stone-200 pt-3">
            <p class="text-sm text-stone-500 italic">No settings declared.</p>
        </div>
        {% endif %}

        {% if plugin.Schedules %}
        {# Rendered from the stored rows, not the live registry: the two differ #}
        {# exactly where an operator needs to look. A disabled plugin's schedule #}
        {# is still here and inert, and an unowned one has stopped for good. #}
        <div class="card-body border-t border-stone-200 pt-3" data-testid="plugin-schedules-{{ plugin.Name }}">
            <h3 class="text-sm font-semibold text-stone-700 mb-2">Schedules</h3>
            <div class="overflow-x-auto">
                <table class="min-w-full text-sm">
                    <thead>
                        <tr class="text-left text-xs uppercase tracking-wide text-stone-500">
                            <th class="py-1 pr-4 font-medium" scope="col">Id</th>
                            <th class="py-1 pr-4 font-medium" scope="col">Every</th>
                            <th class="py-1 pr-4 font-medium" scope="col">Next due</th>
                            <th class="py-1 pr-4 font-medium" scope="col">Runs</th>
                            <th class="py-1 pr-4 font-medium" scope="col">Last outcome</th>
                            <th class="py-1 pr-4 font-medium" scope="col">Run</th>
                        </tr>
                    </thead>
                    <tbody>
                        {% for schedule in plugin.Schedules %}
                        <tr class="border-t border-stone-100" data-testid="plugin-schedule-{{ plugin.Name }}-{{ schedule.ScheduleID }}">
                            <td class="py-1 pr-4 font-mono">{{ schedule.ScheduleID }}</td>
                            <td class="py-1 pr-4 font-mono">{{ schedule.Every }}{% if schedule.Overlap != "skip" %} <span class="card-badge">{{ schedule.Overlap }}</span>{% endif %}</td>
                            <td class="py-1 pr-4">
                                {% if not schedule.Owned %}
                                <span class="card-badge card-badge--danger">Stopped &mdash; no owner</span>
                                {% elif not schedule.Registered %}
                                <span class="card-badge">Not declared</span>
                                {% else %}
                                {{ schedule.NextDueAt|date:"2006-01-02 15:04" }}
                                {% endif %}
                            </td>
                            <td class="py-1 pr-4 font-mono">{{ schedule.Runs }}</td>
                            <td class="py-1 pr-4">
                                {% if schedule.LastStatus %}
                                <span class="{% if schedule.LastStatus == "failed" or schedule.LastStatus == "refused" %}text-red-700{% else %}text-stone-600{% endif %}">{{ schedule.LastStatus }}</span>
                                {% if schedule.LastError %}
                                <span class="text-stone-500">&mdash; {{ schedule.LastError }}</span>
                                {% endif %}
                                {% else %}
                                <span class="text-stone-500 italic">never run</span>
                                {% endif %}
                            </td>
                            <td class="py-1 pr-4">
                                {# Offered only where it would work. A stopped or undeclared #}
                                {# schedule refuses with 409, and a button whose only outcome #}
                                {# is a refusal is a dead control -- the same rule the action #}
                                {# lists follow, applied to the one predicate the row already #}
                                {# renders in the Next due column. #}
                                {% if schedule.Owned and schedule.Registered %}
                                {# Keeps method and action so the native POST is the no-JS path; #}
                                {# @submit.prevent takes over when Alpine is present, because a #}
                                {# navigation here would return a byte-identical row, turn an #}
                                {# ordinary refusal into a full-page error, and tear down the #}
                                {# jobs panel's EventSource before it could announce the run. #}
                                {# Interpolating both values into x-data is safe only because #}
                                {# each has an enforced grammar with no apostrophe: see #}
                                {# validPluginName and validScheduleID. #}
                                <form method="POST" action="/v1/plugin/schedule/run"
                                      x-data="pluginScheduleRun('{{ plugin.Name }}', '{{ schedule.ScheduleID }}')"
                                      @submit.prevent="run">
                                    <input type="hidden" name="name" value="{{ plugin.Name }}">
                                    <input type="hidden" name="scheduleId" value="{{ schedule.ScheduleID }}">
                                    {# aria-label rather than an sr-only span: this table sits #}
                                    {# inside overflow-x-auto, which an absolutely positioned #}
                                    {# .sr-only escapes and then widens the document. #}
                                    {# The visible text leads the accessible name, so "Run now" #}
                                    {# stays a contiguous substring of it — WCAG 2.5.3. #}
                                    <button type="submit"
                                            class="inline-flex justify-center py-1 px-3 border border-stone-300 shadow-sm text-xs font-medium font-mono rounded-md text-stone-700 bg-white hover:bg-stone-50 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600 disabled:opacity-50"
                                            aria-label="Run now: {{ schedule.ScheduleID }}"
                                            :disabled="busy"
                                            data-testid="plugin-schedule-run-{{ plugin.Name }}-{{ schedule.ScheduleID }}">
                                        Run now
                                    </button>
                                    {# Both regions stay in the tree and only their text changes. #}
                                    {# A role="status" that is display:none until it has something #}
                                    {# to say is not reliably announced — the same Finding 4 the #}
                                    {# settings form above records. #}
                                    <span role="status"
                                          class="block text-amber-700 text-xs mt-1"
                                          data-testid="plugin-schedule-run-status-{{ plugin.Name }}-{{ schedule.ScheduleID }}"
                                          x-text="started ? 'Started. Reload for the outcome.' : ''"></span>
                                    <span role="alert"
                                          class="block text-red-700 text-xs mt-1"
                                          data-testid="plugin-schedule-run-error-{{ plugin.Name }}-{{ schedule.ScheduleID }}"
                                          x-text="error"></span>
                                </form>
                                {% else %}
                                <span class="text-stone-500 italic">&mdash;</span>
                                {% endif %}
                            </td>
                        </tr>
                        {% endfor %}
                    </tbody>
                </table>
            </div>
            <p class="text-xs text-stone-500 mt-2">
                Each run executes as the operator who enabled this plugin. A schedule whose owner
                has been deleted stops rather than falling back to an administrator.
            </p>
        </div>
        {% endif %}

        {% if plugin.ScheduledDownloads %}
        <div class="card-body border-t border-stone-200 pt-3" data-testid="plugin-scheduled-downloads-{{ plugin.Name }}">
            <h3 class="text-sm font-semibold text-stone-700 mb-2">Deferred downloads</h3>
            <div class="overflow-x-auto">
                <table class="min-w-full text-sm">
                    <caption class="sr-only">Deferred downloads submitted by {{ plugin.Name }}</caption>
                    <thead>
                        <tr class="text-left text-xs uppercase tracking-wide text-stone-500">
                            <th class="py-1 pr-4 font-medium" scope="col">Due</th>
                            <th class="py-1 pr-4 font-medium" scope="col">URL</th>
                            <th class="py-1 pr-4 font-medium" scope="col">State</th>
                            <th class="py-1 pr-4 font-medium" scope="col">Attempts</th>
                            <th class="py-1 pr-4 font-medium" scope="col">Job / error</th>
                        </tr>
                    </thead>
                    <tbody>
                        {% for scheduled in plugin.ScheduledDownloads %}
                        <tr class="border-t border-stone-100" data-testid="plugin-scheduled-download-{{ plugin.Name }}-{{ scheduled.ID }}">
                            <td class="py-1 pr-4 font-mono"><time datetime="{{ scheduled.DueAt|date:"2006-01-02T15:04:05Z07:00" }}">{{ scheduled.DueAt|date:"2006-01-02 15:04 -07:00" }}</time></td>
                            <td class="py-1 pr-4 break-all"><span class="font-mono">{{ scheduled.URL }}</span></td>
                            <td class="py-1 pr-4">
                                {% if scheduled.StatusLabel == "stopped" %}
                                <span class="card-badge card-badge--danger">Stopped &mdash; no owner</span>
                                {% elif scheduled.StatusLabel == "failed" %}
                                <span class="text-red-700">failed</span>
                                {% elif scheduled.StatusLabel == "cancelled" %}
                                <span class="text-stone-600">cancelled</span>
                                {% else %}
                                <span class="text-stone-600">{{ scheduled.StatusLabel }}</span>
                                {% endif %}
                            </td>
                            <td class="py-1 pr-4 font-mono">{{ scheduled.Attempts }}</td>
                            <td class="py-1 pr-4">
                                {% if scheduled.JobID %}
                                <span class="font-mono">{{ scheduled.JobID }}</span>
                                {% endif %}
                                {% if scheduled.LastError %}
                                <span class="text-stone-500">{% if scheduled.JobID %} &mdash; {% endif %}{{ scheduled.LastError }}</span>
                                {% elif not scheduled.JobID %}
                                <span class="text-stone-500 italic">&mdash;</span>
                                {% endif %}
                            </td>
                        </tr>
                        {% endfor %}
                    </tbody>
                </table>
            </div>
            <p class="text-xs text-stone-500 mt-2">
                Deferred downloads run once under the plugin's network policy and as the user who submitted them.
                If that user is deleted before a pending row fires, the row stops rather than falling back to an administrator.
            </p>
        </div>
        {% endif %}
    </div>
    {% endfor %}
</div>
{% endblock %}
