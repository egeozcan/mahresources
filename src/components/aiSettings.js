import { createHttpEntityBrowseSource } from '../selector/httpEntityBrowseSource.ts';
import { selectorRegistry } from '../selector/selectorRegistry.ts';
import { focusedElement, restoreFocus } from '../utils/focus.js';
import { humanizeDuration, parseDurationForEcho } from './settingValues.js';

const PROVIDERS = [
  { id: 'deepseek', label: 'DeepSeek' },
  { id: 'openrouter', label: 'OpenRouter' },
  { id: 'openai', label: 'OpenAI' },
  { id: 'anthropic', label: 'Anthropic' },
  { id: 'custom', label: 'OpenAI-compatible (custom endpoint)' },
];

const CUSTOM_BASE_URL = 'ai_custom_base_url';

const OFF = 'off';
const OFF_CHOICE = { id: OFF, label: 'Off' };
const PLAIN_HTTP = 'ai_plugin_allow_plain_http';
const ALL_TAGS = 'ai_assistant_all_tags';
const TAGS = 'ai_assistant_tags';

// The features that are off until an administrator chooses a provider, and what
// their forms say. Each has a saved input per provider and can offer further ones.
const OPT_IN = {
  plugin: {
    hint: 'Plugins that have the permission can prepare a request. Nothing goes out until a person has seen it and pressed Send. The provider bills your key.',
    off: 'Plugins cannot ask an AI until you choose a provider.',
    ready: 'Ready for requests from plugins.',
    savedOff: 'Saved. Plugins cannot ask an AI.',
    destinations: 'Plugins can send to',
    offer: 'The person chooses among these in the review window. Without a tick, a provider gets nothing from plugins.',
    noOffer: 'No other provider has a key and a model saved for plugins. To add one, choose it above, name its model and save, then go back to this one.',
  },
  assistant: {
    hint: 'People can chat with this model about items they add to a chat. It reads nothing else in the library. The provider bills your key.',
    off: 'The chat is hidden until you choose a provider.',
    ready: 'Ready to chat.',
    savedOff: 'Saved. The chat is hidden.',
    destinations: 'Chats can go to',
    offer: 'People can choose one of these for a chat. Without a tick, a provider gets nothing from chats.',
    noOffer: 'No other provider has a key and a model saved for the assistant. To add one, choose it above, name its model and save, then go back to this one.',
  },
};

const INPUTS = [
  { id: 'text', label: 'Text only' },
  { id: 'images', label: 'Text and pictures' },
  { id: 'images_pdf', label: 'Text, pictures and PDF' },
];

function defaultProvider(feature) {
  return OPT_IN[feature] ? OFF : 'deepseek';
}

function listed(view) {
  return String(view?.current || '').split(',').map(entry => entry.trim()).filter(Boolean);
}

const KINDS = [
  { id: 'slot', label: 'CSS slot' },
  { id: 'pair', label: 'HTML/CSS pair' },
  { id: 'plan', label: 'Design plan' },
  { id: 'bundle', label: 'Single-call bundle' },
  { id: 'metaschema', label: 'MetaSchema' },
];

function emptyProfile(provider = 'deepseek') {
  return {
    provider, model: '', max_tokens: '0', timeout: '0s', input: 'images_pdf', reason: '', error: '', flash: '',
    kinds: Object.fromEntries(KINDS.map(kind => [kind.id, { model: '', max_tokens: '0', timeout: '0s' }])),
  };
}

function emptyRun() {
  return { mode: 'harness', maxTurns: '10', deadline: '300s', tokenBudget: '400000', reason: '', error: '', flash: '' };
}

function editValue(view) {
  if (!view || view.current == null) return '';
  if (view.type === 'duration') return `${Number(view.current) / 1e9}s`;
  return String(view.current);
}

async function responseData(response) {
  let data;
  try { data = await response.json(); } catch { data = null; }
  if (!response.ok) {
    const errors = Array.isArray(data?.errors)
      ? data.errors.map(error => error?.message).filter(message => typeof message === 'string').join(', ')
      : '';
    const message = errors || data?.error || data?.message || `Request failed (${response.status}).`;
    throw new Error(message);
  }
  return data;
}

export function aiSettings() {
  return {
    providers: PROVIDERS,
    kinds: KINDS,
    inputs: INPUTS,
    features: [{ id: 'mrql', label: 'MRQL generation' }, { id: 'template', label: 'Template generation' }, { id: 'plugin', label: 'Requests from plugins' }, { id: 'assistant', label: 'Assistant' }],
    settings: {},
    profiles: { mrql: emptyProfile(), template: emptyProfile(), plugin: emptyProfile(OFF), assistant: emptyProfile(OFF) },
    // What the opt-in forms edit beside the selected provider's profile: the
    // ticked further providers, and for plugins the plain-HTTP switch, for the
    // assistant the tags ({ ID, Name }) it may see.
    access: { plugin: { offer: [], allowPlainHTTP: false }, assistant: { offer: [], allTags: false, tags: [] } },
    tagNamesError: '',
    credentials: Object.fromEntries(PROVIDERS.map(provider => [provider.id, {
      value: '', configured: false, bootConfigured: false, overridden: false, error: '', flash: '',
    }])),
    effective: {},
    // The custom provider's base URL (ai_custom_base_url), saved on its own.
    endpoint: { value: '', saved: '', reason: '', error: '', flash: '' },
    // The Generation run settings of template generation (ai_template_generation_mode,
    // _max_turns, _run_deadline, _run_token_budget), edited as strings.
    run: emptyRun(),
    loading: true,
    loaded: false,
    busy: false,
    error: '',
    effectiveError: '',
    _controller: null,
    _disposed: false,

    async init() {
      this._controller = new AbortController();
      // Tells the settings page (adminSettingsPage.js) that the AI section has
      // rendered or failed, exactly once, so search can count its cards.
      let announced = false;
      const announce = () => {
        if (announced || this._disposed) return;
        announced = true;
        this.$dispatch?.('settings:ai-ready', { loaded: this.loaded });
      };
      try {
        const response = await fetch('/v1/admin/settings', {
          headers: { Accept: 'application/json' }, signal: this._controller.signal,
        });
        const views = await responseData(response);
        if (this._disposed) return;
        this._adoptViews(views);
        for (const { id } of this.features) this._loadProfile(id);
        for (const feature of Object.keys(OPT_IN)) this._loadAccess(feature);
        this._loadRun();
        this._loadEndpoint();
        this.loaded = true;
        announce();
        await this._refreshEffective();
      } catch (error) {
        if (!this._disposed) this.error = error.message || 'Could not load AI settings.';
        announce();
      } finally {
        this.loading = false;
      }
    },

    destroy() {
      this._disposed = true;
      this._controller?.abort();
      for (const credential of Object.values(this.credentials)) credential.value = '';
    },

    _adoptViews(views) {
      if (!Array.isArray(views)) throw new Error('The server returned invalid settings.');
      this.settings = Object.fromEntries(views.filter(view => view.group === 'ai').map(view => [view.key, view]));
      for (const provider of this.providers) {
        const view = this.settings[`ai_${provider.id}_api_key`];
        const credential = this.credentials[provider.id];
        credential.configured = !!view?.configured;
        credential.bootConfigured = !!view?.bootConfigured;
        credential.overridden = !!view?.overridden;
      }
      this.endpoint.saved = this.settings[CUSTOM_BASE_URL]?.current || '';
    },

    _loadEndpoint() {
      this.endpoint.value = this.endpoint.saved;
    },

    async saveEndpoint() {
      const endpoint = this.endpoint;
      endpoint.error = '';
      endpoint.flash = '';
      const value = endpoint.value.trim();
      if (value && !/^https?:\/\/[^/\s]/i.test(value)) {
        endpoint.error = 'Enter an http or https URL such as http://host:8080/v1, or leave it empty.';
        return;
      }
      if (await this._apply({ [CUSTOM_BASE_URL]: value }, [], endpoint.reason, endpoint)) {
        this._loadEndpoint();
        endpoint.flash = value ? 'Saved. New requests use this endpoint.' : 'Base URL cleared. The custom provider is unavailable until one is saved.';
      }
    },

    async resetEndpoint() {
      const endpoint = this.endpoint;
      if (await this._apply({}, [CUSTOM_BASE_URL], endpoint.reason, endpoint)) {
        this._loadEndpoint();
        endpoint.flash = 'Base URL reset.';
      }
    },

    unavailableHint(provider) {
      return provider === 'custom'
        ? 'Unavailable until the custom provider has a base URL and model.'
        : 'Unavailable until the selected provider has a key and model.';
    },

    _loadProfile(feature, provider = this.settings[`ai_${feature}_provider`]?.current || defaultProvider(feature)) {
      const previous = this.profiles[feature];
      const profile = emptyProfile(provider);
      profile.reason = previous.reason;
      for (const field of ['model', 'max_tokens', 'timeout']) {
        const value = editValue(this.settings[`ai_${feature}_${provider}_${field}`]);
        profile[field] = value || (field === 'model' ? '' : field === 'timeout' ? '0s' : '0');
      }
      if (feature === 'template') {
        for (const kind of this.kinds) {
          for (const field of ['model', 'max_tokens', 'timeout']) {
            const value = editValue(this.settings[`ai_template_${provider}_${kind.id}_${field}`]);
            profile.kinds[kind.id][field] = value || (field === 'model' ? '' : field === 'timeout' ? '0s' : '0');
          }
        }
      }
      if (OPT_IN[feature]) {
        profile.input = this.settings[`ai_${feature}_${provider}_input`]?.current || profile.input;
      }
      this.profiles[feature] = profile;
    },

    _loadAccess(feature) {
      const access = this.access[feature];
      access.offer = listed(this.settings[`ai_${feature}_also_offer`]);
      if (feature === 'plugin') access.allowPlainHTTP = this.plainHTTPAllowed();
      if (feature === 'assistant') {
        access.allTags = Number(this.settings[ALL_TAGS]?.current) === 1;
        this._loadTags();
      }
    },

    // Only ids are saved. A tag goes by its number until the server has told its
    // name, so a form saved before that, or without an answer, loses none.
    async _loadTags() {
      const ids = [...new Set(listed(this.settings[TAGS]).map(Number))];
      const known = new Map(this.access.assistant.tags.map(tag => [tag.ID, tag]));
      this.showTags(ids.map(ID => known.get(ID) || { ID, Name: `Tag #${ID}` }));
      this.tagNamesError = '';
      if (!ids.length) return;
      try {
        const found = await createHttpEntityBrowseSource().resolve({ entity: 'tag', constraints: '', ids }, this._controller?.signal);
        if (this._disposed) return;
        const names = new Map(found.map(tag => [tag.ID, tag.Name]));
        // What is in the picker by now, which may not be what was saved.
        this.showTags(this.access.assistant.tags.map(tag => (ids.includes(tag.ID)
          ? { ID: tag.ID, Name: names.get(tag.ID) ?? `Tag #${tag.ID} (deleted)` } : tag)));
      } catch {
        if (!this._disposed) this.tagNamesError = 'Could not load the names of these tags.';
      }
    },

    // Also called by the picker when it appears, for what was loaded before that.
    showTags(tags) {
      this.access.assistant.tags = tags;
      const form = globalThis.document?.getElementById('ai-assistant');
      selectorRegistry.get(form, TAGS)?.replaceRawValues(tags, { silent: true });
    },

    // The tag picker reports each choice here.
    setAssistantTags(change) {
      this.access.assistant.tags = change.current.map(option => option.raw);
    },

    // The saved switch, not the box in the form.
    plainHTTPAllowed() {
      return Number(this.settings[PLAIN_HTTP]?.current) === 1;
    },

    // The copy of an opt-in feature, undefined for the others.
    optIn(feature) {
      return OPT_IN[feature];
    },

    providerChoices(feature) {
      return OPT_IN[feature] ? [OFF_CHOICE, ...this.providers] : this.providers;
    },

    savedModel(feature, provider) {
      return this.settings[`ai_${feature}_${provider}_model`]?.current || '';
    },

    // Providers that can stand beside the selected one: those with a key (or,
    // for the custom one, a base URL) and a saved model for this feature.
    offerableProviders(feature) {
      return this.providers.filter(({ id }) => id !== this.profiles[feature].provider && this.savedModel(feature, id)
        && (id === 'custom' ? this.endpoint.saved : this.credentials[id].configured));
    },

    // Who the feature can send to as the server has it, whatever the form says.
    destinationsText(feature) {
      const names = (this.effective[feature]?.destinations || [])
        .map(to => to.label === 'your own model' ? `${to.label} (${to.host})` : to.label);
      return `${OPT_IN[feature].destinations}: ${names.join(', ') || 'nobody'}`;
    },

    readinessText(feature) {
      const profile = this.effective[feature];
      if (profile.provider === OFF) return OPT_IN[feature].off;
      if (!profile.configured) return this.unavailableHint(profile.provider);
      return OPT_IN[feature]?.ready || 'Ready to generate.';
    },

    _loadRun() {
      const run = emptyRun();
      run.reason = this.run.reason;
      run.mode = this.settings.ai_template_generation_mode?.current || run.mode;
      run.maxTurns = editValue(this.settings.ai_template_max_turns) || run.maxTurns;
      run.deadline = editValue(this.settings.ai_template_run_deadline) || run.deadline;
      run.tokenBudget = editValue(this.settings.ai_template_run_token_budget) || run.tokenBudget;
      this.run = run;
    },

    async saveRun() {
      const run = this.run;
      run.error = '';
      run.flash = '';
      const turns = String(run.maxTurns).trim();
      const budget = String(run.tokenBudget).trim();
      const deadline = String(run.deadline).trim();
      if (run.mode !== 'harness' && run.mode !== 'classic') {
        run.error = 'The mode must be harness or classic.';
        return;
      }
      if (!/^\d+$/.test(turns) || Number(turns) < 1 || Number(turns) > 20) {
        run.error = 'Turns must be a whole number from 1 to 20.';
        return;
      }
      if (!/^\d+$/.test(budget) || Number(budget) < 100000 || Number(budget) > 2000000) {
        run.error = 'The token budget must be a whole number from 100000 to 2000000.';
        return;
      }
      if (!deadline) {
        run.error = 'Enter the run deadline as a duration such as 5m.';
        return;
      }
      const values = {
        ai_template_generation_mode: run.mode,
        ai_template_max_turns: turns,
        ai_template_run_deadline: deadline,
        ai_template_run_token_budget: budget,
      };
      if (await this._apply(values, [], run.reason, run)) {
        this._loadRun();
        this.run.flash = 'Saved. New generation runs use these settings.';
      }
    },

    selectProvider(feature) {
      this._loadProfile(feature, this.profiles[feature].provider);
    },

    // True when any of the space-separated keys is overridden; the page's
    // "Only changed" filter and the card's chip read it.
    cardChanged(keys) {
      return String(keys || '').split(/\s+/).some(key => key && this.settings[key]?.overridden);
    },

    // The provider and model this feature would use with no overrides.
    startupProfile(feature) {
      const provider = this.settings[`ai_${feature}_provider`]?.bootDefault || defaultProvider(feature);
      if (provider === OFF) return OFF_CHOICE.label;
      const model = this.settings[`ai_${feature}_${provider}_model`]?.bootDefault || '';
      return `${this.providerLabel(provider)} / ${model || 'no model'}`;
    },

    // The startup default of one profile field for the provider selected in the
    // form, worded for people.
    fieldStartupDefault(feature, kind, field) {
      const provider = this.profiles[feature]?.provider || defaultProvider(feature);
      const view = this.settings[`ai_${feature}_${provider}_${kind ? kind + '_' : ''}${field}`];
      const value = view?.bootDefault;
      if (field === 'model') return value ? String(value) : '(none)';
      if (field === 'input') return INPUTS.find(input => input.id === value)?.label || '(none)';
      if (field === 'timeout') {
        const ns = Number(value || 0);
        return ns === 0 ? '0s (provider default)' : `${ns / 1e9}s`;
      }
      const n = Number(value || 0);
      return n === 0 ? '0 (provider default)' : String(n);
    },

    // "= 1 minute" under a timeout field, or a hint when it is not a duration.
    timeoutEcho(text) {
      const ns = parseDurationForEcho(String(text ?? '').trim());
      if (ns === null) return String(text ?? '').trim() ? 'Not a duration we recognise. Try 60s or 2m.' : '';
      return ns === 0 ? '= the provider default' : `= ${humanizeDuration(ns)}`;
    },

    providerLabel(id) {
      return [OFF_CHOICE, ...this.providers].find(provider => provider.id === id)?.label || id;
    },

    kindLabel(id) {
      return this.kinds.find(kind => kind.id === id)?.label || id;
    },

    reasoningLabel(mode) {
      return mode === 'provider_default' ? 'model default reasoning' : `thinking ${mode}`;
    },

    async _refreshEffective() {
      try {
        const response = await fetch('/v1/admin/settings/ai-profiles', {
          headers: { Accept: 'application/json' }, signal: this._controller?.signal,
        });
        const effective = await responseData(response);
        if (!this._disposed) {
          this.effective = effective || {};
          this.effectiveError = '';
        }
      } catch {
        if (!this._disposed) {
          this.effective = {};
          this.effectiveError = 'Could not refresh effective profiles. Reload to check their current values.';
        }
      }
    },

    async _apply(values, reset, reason, target) {
      if (this.busy || !this.loaded || this._disposed) return false;
      const previousFocus = globalThis.document ? focusedElement() : null;
      this.busy = true;
      target.error = '';
      target.flash = '';
      // They name who could be sent to before this.
      for (const feature of Object.keys(OPT_IN)) this.profiles[feature].flash = '';
      try {
        const response = await fetch('/v1/admin/settings', {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
          body: JSON.stringify({ values, reset, reason }),
          signal: this._controller?.signal,
        });
        const views = await responseData(response);
        if (this._disposed) return false;
        this._adoptViews(views);
        await this._refreshEffective();
        return !this._disposed;
      } catch (error) {
        if (!this._disposed) target.error = error.message || 'Could not save AI settings.';
        return false;
      } finally {
        this.busy = false;
        if (previousFocus) this.$nextTick?.(() => {
          // Disabling the fieldset removes focus from its active control. Wait
          // until Alpine enables it again, without overriding a deliberate move.
          if (!this._disposed && !this.busy && previousFocus.isConnected && !focusedElement()) {
            restoreFocus(previousFocus);
          }
        });
      }
    },

    async saveProfile(feature) {
      const profile = this.profiles[feature];
      profile.error = '';
      profile.flash = '';
      if (profile.provider === OFF) {
        // The rest of the form is hidden and stays as it is saved.
        if (await this._apply({ [`ai_${feature}_provider`]: OFF }, [], profile.reason, profile)) {
          this._loadProfile(feature);
          this._loadAccess(feature);
          this.profiles[feature].flash = OPT_IN[feature].savedOff;
        }
        return;
      }
      if (!profile.model.trim()) {
        profile.error = 'Enter a model ID for the selected provider.';
        return;
      }
      const prefix = `ai_${feature}_${profile.provider}_`;
      const values = { [`ai_${feature}_provider`]: profile.provider };
      const addFields = (fields, keyPrefix) => {
        const tokens = fields.max_tokens === '' ? '0' : String(fields.max_tokens);
        if (!/^\d+$/.test(tokens) || Number(tokens) > 65536) {
          profile.error = 'Output token limits must be whole numbers from 0 to 65536.';
          return false;
        }
        values[keyPrefix + 'model'] = fields.model.trim();
        values[keyPrefix + 'max_tokens'] = tokens;
        values[keyPrefix + 'timeout'] = fields.timeout.trim() || '0s';
        return true;
      };
      if (!addFields(profile, prefix)) return;
      if (feature === 'template') {
        for (const kind of this.kinds) {
          if (!addFields(profile.kinds[kind.id], `${prefix}${kind.id}_`)) return;
        }
      }
      if (OPT_IN[feature]) {
        const access = this.access[feature];
        values[`${prefix}input`] = profile.input;
        // Only what the form shows a box for: a tick whose provider lost its key
        // or model must not come back with them.
        values[`ai_${feature}_also_offer`] = this.offerableProviders(feature).map(({ id }) => id)
          .filter(id => access.offer.includes(id)).join(',');
        if (feature === 'plugin') values[PLAIN_HTTP] = access.allowPlainHTTP ? '1' : '0';
        if (feature === 'assistant') {
          values[ALL_TAGS] = access.allTags ? '1' : '0';
          values[TAGS] = access.tags.map(tag => tag.ID).join(',');
        }
      }
      if (await this._apply(values, [], profile.reason, profile)) {
        this._loadProfile(feature);
        if (OPT_IN[feature]) {
          this._loadAccess(feature);
          this.profiles[feature].flash = this.effective[feature] ? `Saved. ${this.destinationsText(feature)}.` : 'Saved.';
          return;
        }
        this.profiles[feature].flash = 'Saved. New generation requests use this profile.';
      }
    },

    async resetProfile(feature) {
      const profile = this.profiles[feature];
      const keys = Object.keys(this.settings).filter(key => key.startsWith(`ai_${feature}_`));
      if (await this._apply({}, keys, profile.reason, profile)) {
        this._loadProfile(feature);
        if (feature === 'template') this._loadRun();
        if (OPT_IN[feature]) this._loadAccess(feature);
        this.profiles[feature].flash = 'Reset this feature to its startup defaults.';
      }
    },

    async replaceCredential(provider) {
      const credential = this.credentials[provider];
      credential.error = '';
      credential.flash = '';
      if (!credential.value) {
        credential.error = 'Enter a new API key to replace the saved key.';
        return;
      }
      if (this.busy || !this.loaded || this._disposed) return;
      const value = credential.value;
      credential.value = '';
      if (await this._apply({ [`ai_${provider}_api_key`]: value }, [], '', credential)) {
        credential.flash = 'Key replaced.';
      }
    },

    async clearCredential(provider) {
      const credential = this.credentials[provider];
      credential.value = '';
      if (await this._apply({ [`ai_${provider}_api_key`]: '' }, [], '', credential)) {
        credential.flash = 'Key cleared. Environment fallback is disabled until Reset.';
      }
    },

    async resetCredential(provider) {
      const credential = this.credentials[provider];
      credential.value = '';
      if (await this._apply({}, [`ai_${provider}_api_key`], '', credential)) {
        credential.flash = 'Key reset to the environment fallback.';
      }
    },
  };
}
