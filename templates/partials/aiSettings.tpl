<section id="section-ai" data-settings-section="ai" class="rounded-lg bg-white border border-stone-200 p-5 space-y-5"
         aria-labelledby="ai-settings-heading" data-testid="ai-settings" x-data="aiSettings()" :aria-busy="loading || busy">
  <header class="space-y-1">
    <h2 id="ai-settings-heading" tabindex="-1" class="text-base font-semibold text-stone-800 rounded focus:outline-hidden focus:ring-2 focus:ring-amber-500">AI generation</h2>
    <p class="text-sm text-stone-600">Choose providers and models for new generation requests. Saving does not make a provider call.</p>
  </header>
  <p x-show="loading" class="text-sm text-stone-600" role="status">Loading AI settings…</p>
  <p x-show="error" x-text="error" class="text-sm text-red-700" role="alert"></p>
  <p x-show="effectiveError" x-text="effectiveError" class="text-sm text-amber-800" role="status"></p>

  <div x-show="loaded" x-cloak class="space-y-6">
    <div id="ai-models" data-settings-item data-ai-item tabindex="-1" class="space-y-3 rounded focus:outline-hidden focus:ring-2 focus:ring-amber-500"
         data-search-text="{{ aiCards.Models.SearchText }}" data-search-visible="{{ aiCards.Models.SearchVisible }}" data-search-more="{{ aiCards.Models.SearchMore }}" data-search-details="{{ aiCards.Models.SearchDetails }}"
         :data-changed="cardChanged('{{ aiCards.Models.Keys }}') ? 'true' : 'false'">
      <div class="flex flex-wrap items-center gap-2"><p class="text-sm text-stone-700">{{ aiCards.Models.SummaryText }}</p><span x-show="cardChanged('{{ aiCards.Models.Keys }}')" class="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium bg-amber-100 text-amber-800">Changed from default</span></div>
    <div class="grid grid-cols-1 xl:grid-cols-2 gap-5">
      <template x-for="feature in features" :key="feature.id">
        <form :id="'ai-' + feature.id" tabindex="-1" class="border border-stone-200 rounded-md p-4 min-w-0 focus:outline-hidden focus:ring-2 focus:ring-amber-500" novalidate
              :data-testid="'ai-' + feature.id + '-profile'" @submit.prevent="saveProfile(feature.id)">
          <fieldset class="min-w-0 space-y-3" :disabled="busy || loading">
            <legend class="font-semibold text-stone-800 mb-3" x-text="feature.label"></legend>
            <div>
              <label :for="'ai-' + feature.id + '-provider'" class="block text-sm font-medium text-stone-800">Provider</label>
              <select :id="'ai-' + feature.id + '-provider'" x-model="profiles[feature.id].provider" @change="selectProvider(feature.id)"
                      :aria-describedby="optIn(feature.id) ? 'ai-' + feature.id + '-provider-hint' : null"
                      class="mt-1 w-full border border-stone-300 rounded px-2 py-1 text-sm focus:outline-hidden focus:ring-2 focus:ring-amber-500">
                <template x-for="provider in providerChoices(feature.id)" :key="provider.id">
                  <option :value="provider.id" x-text="provider.label"></option>
                </template>
              </select>
              <template x-if="optIn(feature.id)">
                <p :id="'ai-' + feature.id + '-provider-hint'" class="text-xs text-stone-600 mt-1" x-text="optIn(feature.id).hint"></p>
              </template>
            </div>
            <div x-show="profiles[feature.id].provider !== 'off'">
              <label :for="'ai-' + feature.id + '-model'" class="block text-sm font-medium text-stone-800">Model ID</label>
              <input type="text" :id="'ai-' + feature.id + '-model'" x-model="profiles[feature.id].model" required autocomplete="off" spellcheck="false"
                     :aria-describedby="'ai-' + feature.id + '-model-hint'"
                     class="mt-1 w-full border border-stone-300 rounded px-2 py-1 text-sm font-mono focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
              <p :id="'ai-' + feature.id + '-model-hint'" class="text-xs text-stone-600 mt-1">Enter the exact model ID from the selected provider. Default (set at startup): <span class="font-mono" x-text="fieldStartupDefault(feature.id, '', 'model')"></span></p>
            </div>
            <template x-if="optIn(feature.id)">
              <div x-show="profiles[feature.id].provider !== 'off'">
                <label :for="'ai-' + feature.id + '-input'" class="block text-sm font-medium text-stone-800">What this model can read</label>
                <select :id="'ai-' + feature.id + '-input'" x-model="profiles[feature.id].input" :aria-describedby="'ai-' + feature.id + '-input-hint'"
                        class="mt-1 w-full border border-stone-300 rounded px-2 py-1 text-sm focus:outline-hidden focus:ring-2 focus:ring-amber-500">
                  <template x-for="input in inputs" :key="input.id">
                    <option :value="input.id" x-text="input.label"></option>
                  </template>
                </select>
                <p :id="'ai-' + feature.id + '-input-hint'" class="text-xs text-stone-600 mt-1">Saved for each provider. Only what the model reads can be sent to it. Default (set at startup): <span x-text="fieldStartupDefault(feature.id, '', 'input')"></span></p>
              </div>
            </template>
            <p class="text-xs text-stone-600">Default (set at startup): <span x-text="startupProfile(feature.id)"></span></p>

            <details data-advanced x-show="profiles[feature.id].provider !== 'off'" class="border-t border-stone-200 pt-3">
              <summary @click="releaseDetails($event)" class="text-sm font-medium text-stone-700 cursor-pointer focus:outline-hidden focus:ring-2 focus:ring-amber-500" x-text="optIn(feature.id) ? 'Advanced limits' : 'Advanced limits and template call profiles'"></summary>
              <div class="space-y-4 mt-3">
                <p class="text-xs text-stone-600">Output limits include reasoning where the provider counts it.</p>
                <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  <div>
                    <label :for="'ai-' + feature.id + '-tokens'" class="block text-sm font-medium text-stone-800">Default output token limit</label>
                    <input type="number" min="0" max="65536" step="1" :id="'ai-' + feature.id + '-tokens'" x-model="profiles[feature.id].max_tokens"
                           :aria-describedby="'ai-' + feature.id + '-tokens-hint'"
                           class="mt-1 w-full border border-stone-300 rounded px-2 py-1 text-sm font-mono focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
                    <p :id="'ai-' + feature.id + '-tokens-hint'" class="text-xs text-stone-600 mt-1">Most tokens one reply may use. 0 = the provider's default. Default (set at startup): <span x-text="fieldStartupDefault(feature.id, '', 'max_tokens')"></span></p>
                  </div>
                  <div>
                    <label :for="'ai-' + feature.id + '-timeout'" class="block text-sm font-medium text-stone-800">Default call timeout</label>
                    <input type="text" :id="'ai-' + feature.id + '-timeout'" x-model="profiles[feature.id].timeout" spellcheck="false"
                           :aria-describedby="'ai-' + feature.id + '-timeout-hint'"
                           class="mt-1 w-full border border-stone-300 rounded px-2 py-1 text-sm font-mono focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
                    <p :id="'ai-' + feature.id + '-timeout-hint'" class="text-xs text-stone-600 mt-1">Longest one call may take, such as 60s or 2m. 0s = the provider's default. Default (set at startup): <span x-text="fieldStartupDefault(feature.id, '', 'timeout')"></span> <span class="block text-stone-800" x-text="timeoutEcho(profiles[feature.id].timeout)"></span></p>
                  </div>
                </div>
                <template x-if="feature.id === 'template'">
                  <div class="space-y-3">
                    <p class="text-xs text-stone-600">Leave a call's model empty to use the default model. Its 0 limits inherit the call profile shown below.</p>
                    <template x-for="kind in kinds" :key="kind.id">
                      <fieldset class="border border-stone-200 rounded p-3 min-w-0 space-y-2">
                        <legend class="text-sm font-medium text-stone-700 px-1" x-text="kind.label"></legend>
                        <div>
                          <label :for="'ai-template-' + kind.id + '-model'" class="block text-xs font-medium text-stone-700">Model override</label>
                          <input type="text" :id="'ai-template-' + kind.id + '-model'" x-model="profiles.template.kinds[kind.id].model" autocomplete="off" spellcheck="false"
                                 :aria-describedby="'ai-template-' + kind.id + '-model-hint'"
                                 class="mt-1 w-full border border-stone-300 rounded px-2 py-1 text-sm font-mono focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
                          <p :id="'ai-template-' + kind.id + '-model-hint'" class="text-xs text-stone-600 mt-1">Empty = use the default model above. Default (set at startup): <span class="font-mono" x-text="fieldStartupDefault('template', kind.id, 'model')"></span></p>
                        </div>
                        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
                          <div>
                            <label :for="'ai-template-' + kind.id + '-tokens'" class="block text-xs font-medium text-stone-700">Output token limit</label>
                            <input type="number" min="0" max="65536" step="1" :id="'ai-template-' + kind.id + '-tokens'" x-model="profiles.template.kinds[kind.id].max_tokens"
                                   :aria-describedby="'ai-template-' + kind.id + '-tokens-hint'"
                                   class="mt-1 w-full border border-stone-300 rounded px-2 py-1 text-sm font-mono focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
                            <p :id="'ai-template-' + kind.id + '-tokens-hint'" class="text-xs text-stone-600 mt-1">0 = use the default above. Default (set at startup): <span x-text="fieldStartupDefault('template', kind.id, 'max_tokens')"></span></p>
                          </div>
                          <div>
                            <label :for="'ai-template-' + kind.id + '-timeout'" class="block text-xs font-medium text-stone-700">Call timeout</label>
                            <input type="text" :id="'ai-template-' + kind.id + '-timeout'" x-model="profiles.template.kinds[kind.id].timeout" spellcheck="false"
                                   :aria-describedby="'ai-template-' + kind.id + '-timeout-hint'"
                                   class="mt-1 w-full border border-stone-300 rounded px-2 py-1 text-sm font-mono focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
                            <p :id="'ai-template-' + kind.id + '-timeout-hint'" class="text-xs text-stone-600 mt-1">0s = use the default above. Default (set at startup): <span x-text="fieldStartupDefault('template', kind.id, 'timeout')"></span> <span class="block text-stone-800" x-text="timeoutEcho(profiles.template.kinds[kind.id].timeout)"></span></p>
                          </div>
                        </div>
                      </fieldset>
                    </template>
                  </div>
                </template>
              </div>
            </details>

            <template x-if="optIn(feature.id)">
              <div class="border-t border-stone-200 pt-3 space-y-3">
                <p x-show="effective[feature.id]" class="text-sm font-medium text-stone-800 break-words" :data-testid="'ai-' + feature.id + '-destinations'" x-text="destinationsText(feature.id)"></p>
                <fieldset x-show="profiles[feature.id].provider !== 'off'" class="min-w-0 space-y-1" :aria-describedby="'ai-' + feature.id + '-offer-hint'" :data-testid="'ai-' + feature.id + '-offer'">
                  <legend class="text-sm font-medium text-stone-800">Also let people send to</legend>
                  <p :id="'ai-' + feature.id + '-offer-hint'" class="text-xs text-stone-600" x-text="offerableProviders(feature.id).length ? optIn(feature.id).offer : optIn(feature.id).noOffer"></p>
                  <template x-for="provider in offerableProviders(feature.id)" :key="provider.id">
                    <label class="flex items-center gap-2 text-sm text-stone-800">
                      <input type="checkbox" :value="provider.id" x-model="access[feature.id].offer"
                             class="h-6 w-6 shrink-0 rounded border-stone-300 text-amber-700 focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
                      <span class="min-w-0 break-words"><span x-text="provider.label"></span>, <span class="font-mono" x-text="savedModel(feature.id, provider.id)"></span></span>
                    </label>
                  </template>
                </fieldset>
                <template x-if="feature.id === 'plugin'">
                  <div x-show="profiles.plugin.provider !== 'off'">
                    <label class="flex items-center gap-2 text-sm font-medium text-stone-800">
                      <input type="checkbox" id="ai-plugin-plain-http" x-model="access.plugin.allowPlainHTTP"
                             {% if servedOverPlainHTTP %}:aria-describedby="plainHTTPAllowed() ? 'ai-plugin-plain-http-hint' : 'ai-plugin-plain-http-hint ai-plugin-plain-http-here'"{% else %}aria-describedby="ai-plugin-plain-http-hint"{% endif %}
                             class="h-6 w-6 shrink-0 rounded border-stone-300 text-amber-700 focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
                      Also over plain HTTP
                    </label>
                    <p id="ai-plugin-plain-http-hint" class="text-xs text-stone-600 mt-1">A plugin written to do so could then send without anybody pressing Send. Turn this on only if you trust every plugin that has this permission.</p>
                    {% if servedOverPlainHTTP %}<p id="ai-plugin-plain-http-here" x-show="!plainHTTPAllowed()" class="text-sm text-amber-800 mt-1">You are here without a secure connection. Plugins cannot ask an AI from here until this is https or the switch is on.</p>{% endif %}
                  </div>
                </template>
                <template x-if="feature.id === 'assistant'">
                  <fieldset x-show="profiles.assistant.provider !== 'off'" class="min-w-0 space-y-1" aria-describedby="ai-assistant-tag-names-hint" data-testid="ai-assistant-tag-names">
                    <legend class="text-sm font-medium text-stone-800">Tag names</legend>
                    <p id="ai-assistant-tag-names-hint" class="text-xs text-stone-600">The assistant always sees the tags on the items that were added to a chat; the names of other tags can give things away.</p>
                    <label class="flex items-center gap-2 text-sm text-stone-800">
                      <input type="checkbox" id="ai-assistant-all-tags" x-model="access.assistant.allTags"
                             class="h-6 w-6 shrink-0 rounded border-stone-300 text-amber-700 focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
                      Let the assistant see the names of all tags
                    </label>
                    {# Mounted after loading: Browse reads the disabled state of the fieldset only once. #}
                    <template x-if="!loading">
                      <div x-show="!access.assistant.allTags" x-init="$nextTick(() => showTags(access.assistant.tags))">
                        {% include "/partials/form/autocompleter.tpl" with profile='multi' entity='tag' usage='resource' elName='ai_assistant_tags' title='Tags it may always see and suggest' onChange='setAssistantTags' id='ai-assistant-tags' %}
                        <p x-show="tagNamesError" x-text="tagNamesError" class="text-xs text-amber-800 mt-1" role="status"></p>
                      </div>
                    </template>
                  </fieldset>
                </template>
              </div>
            </template>

            <template x-if="effective[feature.id]">
              <div class="text-xs text-stone-600 space-y-1" :data-testid="'ai-' + feature.id + '-effective'">
                <p><span class="font-medium">Currently saved:</span> <span x-text="providerLabel(effective[feature.id].provider)"></span> <span x-show="effective[feature.id].provider !== 'off'">/ <span class="font-mono" x-text="effective[feature.id].model || 'no model configured'"></span></span></p>
                <p x-text="readinessText(feature.id)"></p>
                <template x-if="feature.id !== 'template' && effective[feature.id].provider !== 'off'">
                  <p x-text="effective[feature.id].maxTokens + ' output tokens; ' + effective[feature.id].timeout + ' timeout.'"></p>
                </template>
                <template x-if="feature.id === 'template'">
                  <div class="space-y-1">
                    <p x-text="'Whole-template deadline: ' + effective.template.bundleDeadline + '. Per-call timeouts do not extend this deadline.'"></p>
                    <ul class="list-disc pl-5 space-y-1">
                      <template x-for="profile in (effective.template.profiles || [])" :key="profile.kind">
                        <li><span x-text="kindLabel(profile.kind)"></span>: <span class="font-mono" x-text="profile.model"></span>, <span x-text="profile.maxTokens + ' tokens; ' + profile.timeout + '; ' + reasoningLabel(profile.reasoningMode)"></span></li>
                      </template>
                    </ul>
                  </div>
                </template>
              </div>
            </template>

            <div>
              <label :for="'ai-' + feature.id + '-reason'" class="block text-xs font-medium text-stone-700">Reason (optional)</label>
              <input type="text" :id="'ai-' + feature.id + '-reason'" x-model="profiles[feature.id].reason"
                     class="mt-1 w-full border border-stone-300 rounded px-2 py-1 text-sm focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
            </div>
            <div class="flex flex-wrap gap-2">
              <button type="submit" class="inline-flex items-center px-3 py-1 text-sm font-medium text-white bg-amber-700 rounded hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600">Save profile</button>
              <button type="button" @click="resetProfile(feature.id)" class="inline-flex items-center px-3 py-1 text-sm font-medium text-stone-700 bg-stone-100 border border-stone-300 rounded hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-stone-400">Reset feature</button>
            </div>
          </fieldset>
          <div class="text-xs mt-2 min-h-[1.25rem]" role="status" aria-live="polite">
            <span x-show="profiles[feature.id].flash" x-text="profiles[feature.id].flash" class="text-green-700"></span>
            <span x-show="profiles[feature.id].error" x-text="profiles[feature.id].error" class="text-red-700"></span>
          </div>
        </form>
      </template>
    </div>
      <details data-more-detail class="text-xs text-stone-600">
        <summary @click="releaseDetails($event)" class="cursor-pointer w-fit min-h-[1.5rem] rounded text-stone-700 focus:outline-hidden focus:ring-2 focus:ring-amber-500">More detail</summary>
        <dl class="mt-1 space-y-1 pl-3 border-l border-stone-200">
          {% for d in aiCards.Models.Details %}<div><dt class="inline font-medium text-stone-700">{{ d.Label }}:</dt> <dd class="inline">{{ d.Text }}</dd></div>{% endfor %}
        </dl>
      </details>
    </div>

    <div id="ai-runs" data-settings-item data-ai-item tabindex="-1" class="space-y-3 rounded focus:outline-hidden focus:ring-2 focus:ring-amber-500"
         data-search-text="{{ aiCards.Runs.SearchText }}" data-search-visible="{{ aiCards.Runs.SearchVisible }}" data-search-more="{{ aiCards.Runs.SearchMore }}"
         :data-changed="cardChanged('{{ aiCards.Runs.Keys }}') ? 'true' : 'false'">
      <div class="flex flex-wrap items-center gap-2"><p class="text-sm text-stone-700">{{ aiCards.Runs.SummaryText }}</p><span x-show="cardChanged('{{ aiCards.Runs.Keys }}')" class="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium bg-amber-100 text-amber-800">Changed from default</span></div>
    <form class="border border-stone-200 rounded-md p-4 min-w-0" novalidate data-testid="ai-template-run" @submit.prevent="saveRun()">
      <fieldset class="min-w-0 space-y-3" :disabled="busy || loading">
        <legend class="font-semibold text-stone-800 mb-1">Template generation runs</legend>
        <p class="text-xs text-stone-600">Reset feature on Template generation above also resets these four settings to their defaults (harness, 10 Turns, 5m, 400000 tokens) and the template privacy mode; saving here changes only these four.</p>
        <div class="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-3">
          <div>
            <label for="ai-template-run-mode" class="block text-sm font-medium text-stone-800">Mode</label>
            <select id="ai-template-run-mode" x-model="run.mode"
                    class="mt-1 w-full border border-stone-300 rounded px-2 py-1 text-sm focus:outline-hidden focus:ring-2 focus:ring-amber-500">
              <option value="harness">Harness (tool-calling run)</option>
              <option value="classic">Classic (single call)</option>
            </select>
          </div>
          <div>
            <label for="ai-template-run-turns" class="block text-sm font-medium text-stone-800">Max Turns</label>
            <input type="number" min="1" max="20" step="1" id="ai-template-run-turns" x-model="run.maxTurns" aria-describedby="ai-template-run-turns-hint"
                   class="mt-1 w-full border border-stone-300 rounded px-2 py-1 text-sm font-mono focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
            <p id="ai-template-run-turns-hint" class="text-xs text-stone-500 mt-1">1 to 20. Default 10.</p>
          </div>
          <div>
            <label for="ai-template-run-deadline" class="block text-sm font-medium text-stone-800">Run deadline</label>
            <input type="text" id="ai-template-run-deadline" x-model="run.deadline" spellcheck="false" aria-describedby="ai-template-run-deadline-hint"
                   class="mt-1 w-full border border-stone-300 rounded px-2 py-1 text-sm font-mono focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
            <p id="ai-template-run-deadline-hint" class="text-xs text-stone-500 mt-1">30s to 15m, such as 5m. Default 5m.</p>
          </div>
          <div>
            <label for="ai-template-run-budget" class="block text-sm font-medium text-stone-800">Token budget</label>
            <input type="number" min="100000" max="2000000" step="1" id="ai-template-run-budget" x-model="run.tokenBudget" aria-describedby="ai-template-run-budget-hint"
                   class="mt-1 w-full border border-stone-300 rounded px-2 py-1 text-sm font-mono focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
            <p id="ai-template-run-budget-hint" class="text-xs text-stone-500 mt-1">100000 to 2000000; cached prompt tokens count a quarter. Default 400000.</p>
          </div>
        </div>
        <div>
          <label for="ai-template-run-reason" class="block text-xs font-medium text-stone-700">Reason (optional)</label>
          <input type="text" id="ai-template-run-reason" x-model="run.reason"
                 class="mt-1 w-full border border-stone-300 rounded px-2 py-1 text-sm focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
        </div>
        <button type="submit" class="inline-flex items-center px-3 py-1 text-sm font-medium text-white bg-amber-700 rounded hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600">Save run settings</button>
      </fieldset>
      <div class="text-xs mt-2 min-h-[1.25rem]" role="status" aria-live="polite">
        <span x-show="run.flash" x-text="run.flash" class="text-green-700"></span>
        <span x-show="run.error" x-text="run.error" class="text-red-700"></span>
      </div>
    </form>
      <details data-more-detail class="text-xs text-stone-600">
        <summary @click="releaseDetails($event)" class="cursor-pointer w-fit min-h-[1.5rem] rounded text-stone-700 focus:outline-hidden focus:ring-2 focus:ring-amber-500">More detail</summary>
        <dl class="mt-1 space-y-1 pl-3 border-l border-stone-200">
          {% for d in aiCards.Runs.Details %}<div><dt class="inline font-medium text-stone-700">{{ d.Label }}:</dt> <dd class="inline">{{ d.Text }}</dd></div>{% endfor %}
        </dl>
      </details>
    </div>

    <div id="ai-endpoint" data-settings-item data-ai-item tabindex="-1" class="space-y-3 rounded focus:outline-hidden focus:ring-2 focus:ring-amber-500"
         data-search-text="{{ aiCards.Endpoint.SearchText }}" data-search-visible="{{ aiCards.Endpoint.SearchVisible }}" data-search-more="{{ aiCards.Endpoint.SearchMore }}"
         :data-changed="cardChanged('{{ aiCards.Endpoint.Keys }}') ? 'true' : 'false'">
      <div class="flex flex-wrap items-center gap-2"><p class="text-sm text-stone-700">{{ aiCards.Endpoint.SummaryText }}</p><span x-show="cardChanged('{{ aiCards.Endpoint.Keys }}')" class="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium bg-amber-100 text-amber-800">Changed from default</span></div>
    <form class="border border-stone-200 rounded-md p-4 min-w-0" novalidate data-testid="ai-custom-endpoint" @submit.prevent="saveEndpoint()">
      <fieldset class="min-w-0 space-y-3" :disabled="busy || loading">
        <legend class="font-semibold text-stone-800 mb-1">OpenAI-compatible endpoint</legend>
        <div>
          <label for="ai-custom-base-url" class="block text-sm font-medium text-stone-800">Base URL</label>
          <input type="url" id="ai-custom-base-url" x-model="endpoint.value" autocomplete="off" spellcheck="false" aria-describedby="ai-custom-base-url-hint"
                 class="mt-1 w-full border border-stone-300 rounded px-2 py-1 text-sm font-mono focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
          <p id="ai-custom-base-url-hint" class="text-xs text-stone-600 mt-1">Such as http://host:8080/v1. Empty leaves the custom provider unavailable. Default (set at startup): <span class="font-mono" x-text="settings.ai_custom_base_url?.bootDefault || '(none)'"></span></p>
        </div>
        <div>
          <label for="ai-custom-base-url-reason" class="block text-xs font-medium text-stone-700">Reason (optional)</label>
          <input type="text" id="ai-custom-base-url-reason" x-model="endpoint.reason"
                 class="mt-1 w-full border border-stone-300 rounded px-2 py-1 text-sm focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
        </div>
        <div class="flex flex-wrap gap-2">
          <button type="submit" class="inline-flex items-center px-3 py-1 text-sm font-medium text-white bg-amber-700 rounded hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600">Save base URL</button>
          <button type="button" @click="resetEndpoint()" class="inline-flex items-center px-3 py-1 text-sm font-medium text-stone-700 bg-stone-100 border border-stone-300 rounded hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-stone-400">Reset base URL</button>
        </div>
      </fieldset>
      <div class="text-xs mt-2 min-h-[1.25rem]" role="status" aria-live="polite">
        <span x-show="endpoint.flash" x-text="endpoint.flash" class="text-green-700"></span>
        <span x-show="endpoint.error" x-text="endpoint.error" class="text-red-700"></span>
      </div>
    </form>
      <details data-more-detail class="text-xs text-stone-600">
        <summary @click="releaseDetails($event)" class="cursor-pointer w-fit min-h-[1.5rem] rounded text-stone-700 focus:outline-hidden focus:ring-2 focus:ring-amber-500">More detail</summary>
        <dl class="mt-1 space-y-1 pl-3 border-l border-stone-200">
          {% for d in aiCards.Endpoint.Details %}<div><dt class="inline font-medium text-stone-700">{{ d.Label }}:</dt> <dd class="inline">{{ d.Text }}</dd></div>{% endfor %}
        </dl>
      </details>
    </div>

    <div id="ai-keys" data-settings-item data-ai-item tabindex="-1" aria-labelledby="ai-keys-heading" class="space-y-3 rounded focus:outline-hidden focus:ring-2 focus:ring-amber-500"
         data-search-text="{{ aiCards.Keys.SearchText }}" data-search-visible="{{ aiCards.Keys.SearchVisible }}" data-search-more="{{ aiCards.Keys.SearchMore }}"
         :data-changed="cardChanged('{{ aiCards.Keys.Keys }}') ? 'true' : 'false'">
      <h3 id="ai-keys-heading" tabindex="-1" class="text-sm font-semibold text-stone-800 rounded focus:outline-hidden focus:ring-2 focus:ring-amber-500">Provider API keys</h3>
      <div class="flex flex-wrap items-center gap-2"><p class="text-sm text-stone-700">{{ aiCards.Keys.SummaryText }}</p><span x-show="cardChanged('{{ aiCards.Keys.Keys }}')" class="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium bg-amber-100 text-amber-800">Changed from default</span></div>
      <div class="grid grid-cols-1 lg:grid-cols-2 gap-4">
        <template x-for="provider in providers" :key="provider.id">
          <form class="border border-stone-200 rounded-md p-4 min-w-0" novalidate
                :data-testid="'ai-key-' + provider.id" @submit.prevent="replaceCredential(provider.id)">
            <fieldset class="min-w-0 space-y-2" :disabled="busy || loading">
              <legend class="font-medium text-sm text-stone-800 mb-2" x-text="provider.label"></legend>
              <p class="text-xs text-stone-600" :data-testid="'ai-key-' + provider.id + '-status'" x-text="credentials[provider.id].configured ? 'Key configured' : 'No key configured'"></p>
              <p class="text-xs text-stone-500" x-text="credentials[provider.id].bootConfigured ? 'Environment fallback configured.' : 'No environment fallback configured.'"></p>
              <div>
                <label :for="'ai-key-' + provider.id + '-input'" class="block text-xs font-medium text-stone-700">New API key</label>
                <input type="password" :id="'ai-key-' + provider.id + '-input'" x-model="credentials[provider.id].value" autocomplete="new-password" spellcheck="false"
                       class="mt-1 w-full border border-stone-300 rounded px-2 py-1 text-sm font-mono focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
              </div>
              <div class="flex flex-wrap gap-2">
                <button type="submit" class="inline-flex items-center px-3 py-1 text-sm font-medium text-white bg-amber-700 rounded hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600">Replace key</button>
                <button type="button" @click="clearCredential(provider.id)" class="inline-flex items-center px-3 py-1 text-sm font-medium text-stone-700 bg-stone-100 border border-stone-300 rounded hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-stone-400">Clear key</button>
                <button type="button" @click="resetCredential(provider.id)" class="inline-flex items-center px-3 py-1 text-sm font-medium text-stone-700 bg-stone-100 border border-stone-300 rounded hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-stone-400">Reset key</button>
              </div>
            </fieldset>
            <div class="text-xs mt-2 min-h-[1.25rem]" role="status" aria-live="polite">
              <span x-show="credentials[provider.id].flash" x-text="credentials[provider.id].flash" class="text-green-700"></span>
              <span x-show="credentials[provider.id].error" x-text="credentials[provider.id].error" class="text-red-700"></span>
            </div>
          </form>
        </template>
      </div>
      <details data-more-detail class="text-xs text-stone-600">
        <summary @click="releaseDetails($event)" class="cursor-pointer w-fit min-h-[1.5rem] rounded text-stone-700 focus:outline-hidden focus:ring-2 focus:ring-amber-500">More detail</summary>
        <dl class="mt-1 space-y-1 pl-3 border-l border-stone-200">
          {% for d in aiCards.Keys.Details %}<div><dt class="inline font-medium text-stone-700">{{ d.Label }}:</dt> <dd class="inline">{{ d.Text }}</dd></div>{% endfor %}
        </dl>
      </details>
    </div>
  </div>
</section>
