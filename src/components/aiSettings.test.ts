import { afterEach, describe, expect, test, vi } from 'vitest';
import { aiSettings } from './aiSettings.js';

const providers = ['deepseek', 'openrouter', 'openai', 'anthropic', 'custom'];
const kinds = ['slot', 'pair', 'plan', 'bundle', 'metaschema'];

function setting(key: string, current: string | number | null, type = 'string') {
  return { key, current, bootDefault: current, type, group: 'ai', overridden: false };
}

function settings() {
  const rows: any[] = [];
  for (const provider of providers) {
    rows.push({ ...setting(`ai_${provider}_api_key`, null), secret: true, configured: false, bootConfigured: false });
    for (const feature of ['plugin', 'assistant']) {
      rows.push(setting(`ai_${feature}_${provider}_input`, ['deepseek', 'custom'].includes(provider) ? 'images' : 'images_pdf'));
    }
    for (const feature of ['mrql', 'template', 'plugin', 'assistant']) {
      rows.push(setting(`ai_${feature}_${provider}_model`, provider === 'deepseek' && ['mrql', 'template'].includes(feature) ? 'deepseek-flash' : ''));
      rows.push(setting(`ai_${feature}_${provider}_max_tokens`, 0, 'int'));
      rows.push(setting(`ai_${feature}_${provider}_timeout`, 0, 'duration'));
      if (feature === 'template') {
        for (const kind of kinds) {
          rows.push(setting(`ai_template_${provider}_${kind}_model`, ''));
          rows.push(setting(`ai_template_${provider}_${kind}_max_tokens`, 0, 'int'));
          rows.push(setting(`ai_template_${provider}_${kind}_timeout`, 0, 'duration'));
        }
      }
    }
  }
  rows.push(setting('ai_custom_base_url', ''));
  rows.push(setting('ai_mrql_provider', 'deepseek'), setting('ai_template_provider', 'deepseek'));
  rows.push(setting('ai_plugin_provider', 'off'), setting('ai_plugin_also_offer', ''), setting('ai_plugin_allow_plain_http', 0, 'int'));
  rows.push(setting('ai_assistant_provider', 'off'), setting('ai_assistant_also_offer', ''),
    setting('ai_assistant_all_tags', 0, 'int'), setting('ai_assistant_tags', ''));
  rows.push(setting('ai_template_generation_mode', 'harness'), setting('ai_template_max_turns', 10, 'int'),
    setting('ai_template_run_deadline', 300e9, 'duration'), setting('ai_template_run_token_budget', 400000, 'int'));
  return rows;
}

const off = { provider: 'off', model: '', maxTokens: 8192, timeout: '2m0s', configured: false };

function serve(rows = settings(), plugin: any = off, assistant: any = off, tags: Record<number, string> = {}) {
  const fetcher = vi.fn(async (url: string, options?: RequestInit) => {
    if (url.startsWith('/v1/entity-picker/resolve?')) {
      const query = new URL(url, 'http://localhost').searchParams;
      expect(query.get('entity')).toBe('tag');
      return Response.json({ items: query.getAll('id').map(Number).filter(id => id in tags).map(ID => ({ ID, Name: tags[ID] })) });
    }
    if (url.endsWith('/ai-profiles')) {
      return Response.json({
        mrql: { provider: 'deepseek', model: 'deepseek-flash', maxTokens: 800, timeout: '20s', configured: false },
        template: { provider: 'deepseek', model: 'deepseek-flash', configured: false, profiles: [] },
        plugin,
        assistant,
      });
    }
    return Response.json(rows);
  });
  vi.stubGlobal('fetch', fetcher);
  return fetcher;
}

function lastPayload(fetcher: ReturnType<typeof vi.fn>) {
  const calls = fetcher.mock.calls.filter(([, options]) => options?.method === 'PUT');
  return JSON.parse(calls.at(-1)![1].body);
}

afterEach(() => vi.unstubAllGlobals());

describe('AI settings profiles', () => {
  test('loads provider-specific selections and duration values for editing', async () => {
    const rows = settings();
    rows.find(row => row.key === 'ai_mrql_provider').current = 'openai';
    rows.find(row => row.key === 'ai_mrql_openai_model').current = 'my-model';
    rows.find(row => row.key === 'ai_mrql_openai_timeout').current = 90e9;
    serve(rows);
    const component = aiSettings();
    await component.init();
    expect(component.loading).toBe(false);
    expect(component.profiles.mrql.provider).toBe('openai');
    expect(component.profiles.mrql.model).toBe('my-model');
    expect(component.profiles.mrql.timeout).toBe('90s');
    expect(component.credentials.openai.value).toBe('');
  });

  test('switching provider restores its saved models without borrowing old ones', async () => {
    const rows = settings();
    rows.find(row => row.key === 'ai_template_deepseek_pair_model').current = 'deepseek-pair';
    rows.find(row => row.key === 'ai_template_openai_model').current = 'openai-saved';
    serve(rows);
    const component = aiSettings();
    await component.init();
    component.profiles.template.provider = 'openai';
    component.selectProvider('template');
    expect(component.profiles.template.model).toBe('openai-saved');
    expect(component.profiles.template.kinds.pair.model).toBe('');
    component.profiles.template.provider = 'deepseek';
    component.selectProvider('template');
    expect(component.profiles.template.kinds.pair.model).toBe('deepseek-pair');
  });

  test('saves a provider and all its profile fields atomically, without credentials', async () => {
    const fetcher = serve();
    const component = aiSettings();
    await component.init();
    component.profiles.template.provider = 'anthropic';
    component.selectProvider('template');
    component.profiles.template.model = 'claude-custom';
    component.profiles.template.kinds.pair.model = 'claude-pair';
    component.credentials.anthropic.value = 'unsubmitted-secret';
    await component.saveProfile('template');
    const payload = lastPayload(fetcher);
    expect(payload.values.ai_template_provider).toBe('anthropic');
    expect(payload.values.ai_template_anthropic_model).toBe('claude-custom');
    expect(payload.values.ai_template_anthropic_pair_model).toBe('claude-pair');
    expect(Object.keys(payload.values)).toHaveLength(19);
    expect(JSON.stringify(payload)).not.toContain('api_key');
    expect(JSON.stringify(payload)).not.toContain('unsubmitted-secret');
    expect(component.credentials.anthropic.value).toBe('unsubmitted-secret');
  });

  test('does not submit a profile without a model', async () => {
    const fetcher = serve();
    const component = aiSettings();
    await component.init();
    component.profiles.mrql.provider = 'openai';
    component.selectProvider('mrql');
    await component.saveProfile('mrql');
    expect(component.profiles.mrql.error).toContain('model');
    expect(fetcher.mock.calls.filter(([, options]) => options?.method === 'PUT')).toHaveLength(0);
  });

  test('rejects a token budget outside the server bounds before submission', async () => {
    const fetcher = serve();
    const component = aiSettings();
    await component.init();
    component.profiles.mrql.max_tokens = '65537';
    await component.saveProfile('mrql');
    expect(component.profiles.mrql.error).toContain('65536');
    expect(fetcher.mock.calls.filter(([, options]) => options?.method === 'PUT')).toHaveLength(0);
  });

  test('resets all models and limits of one feature together without touching keys or the other feature', async () => {
    const fetcher = serve();
    const component = aiSettings();
    await component.init();
    await component.resetProfile('mrql');
    const payload = lastPayload(fetcher);
    expect(payload.reset).toContain('ai_mrql_provider');
    expect(payload.reset).toContain('ai_mrql_openai_model');
    expect(payload.reset).toContain('ai_mrql_anthropic_timeout');
    expect(payload.reset).toHaveLength(16);
    expect(payload.reset.every((key: string) => key.startsWith('ai_mrql_'))).toBe(true);
    expect(payload.values).toEqual({});
  });

  test('saving a key preserves edits to a profile', async () => {
    serve();
    const component = aiSettings();
    await component.init();
    component.profiles.mrql.model = 'unsaved-draft-model';
    component.credentials.openai.value = 'new-key';
    await component.replaceCredential('openai');
    expect(component.profiles.mrql.model).toBe('unsaved-draft-model');
  });

  test('validation failures show the API errors message without discarding the draft', async () => {
    const fetcher = serve();
    const component = aiSettings();
    await component.init();
    fetcher.mockImplementation(async () => Response.json({ errors: [{ message: 'Call timeout must not exceed 10m.' }] }, { status: 400 }));
    component.profiles.mrql.timeout = '11m';
    await component.saveProfile('mrql');
    expect(component.profiles.mrql.error).toBe('Call timeout must not exceed 10m.');
    expect(component.profiles.mrql.timeout).toBe('11m');
    expect(component.busy).toBe(false);
  });

  test('a successful save remains successful when refreshing effective values fails', async () => {
    const rows = settings();
    const fetcher = serve(rows);
    const component = aiSettings();
    await component.init();
    fetcher.mockImplementation(async (url: string) => url.endsWith('/ai-profiles')
      ? Response.json({ error: 'Unavailable' }, { status: 503 }) : Response.json(rows));
    await component.saveProfile('mrql');
    expect(component.profiles.mrql.flash).toContain('Saved.');
    expect(component.profiles.mrql.error).toBe('');
    expect(component.effectiveError).toContain('Could not refresh');
    expect(component.effective).toEqual({});
  });

  test('a pending mutation prevents duplicate submissions', async () => {
    const rows = settings();
    const fetcher = serve(rows);
    const component = aiSettings();
    await component.init();
    let finish!: (response: Response) => void;
    fetcher.mockImplementation(async (_url: string, options?: RequestInit) => options?.method === 'PUT'
      ? new Promise<Response>(resolve => { finish = resolve; }) : Response.json({}));
    const first = component.saveProfile('mrql');
    await component.saveProfile('mrql');
    expect(fetcher.mock.calls.filter(([, options]) => options?.method === 'PUT')).toHaveLength(1);
    finish(Response.json(rows));
    await first;
    expect(component.busy).toBe(false);
  });

  for (const destination of ['nowhere', 'another control', 'disconnected input']) {
    test(`restores lost save focus after the DOM update, respecting ${destination}`, async () => {
      const rows = settings();
      const fetcher = serve(rows);
      const component = aiSettings();
      await component.init();
      const doc: any = { body: {}, documentElement: {} };
      const input = {
        isConnected: true,
        matches: () => true,
        focus: vi.fn(() => { doc.activeElement = input; }),
      };
      doc.activeElement = input;
      vi.stubGlobal('document', doc);
      const nextTicks: Array<() => void> = [];
      component.$nextTick = (callback: () => void) => { nextTicks.push(callback); };
      fetcher.mockImplementation(async (_url: string, options?: RequestInit) => {
        // Disabling the fieldset while saving drops browser focus to body.
        if (options?.method === 'PUT') doc.activeElement = doc.body;
        return Response.json(options?.method === 'PUT' ? rows : {});
      });
      await component.saveProfile('mrql');
      expect(component.busy).toBe(false);
      expect(input.focus).not.toHaveBeenCalled();
      if (destination === 'another control') doc.activeElement = {};
      if (destination === 'disconnected input') input.isConnected = false;
      for (const nextTick of nextTicks) nextTick();
      expect(input.focus).toHaveBeenCalledTimes(destination === 'nowhere' ? 1 : 0);
    });
  }
});

describe('write-only credential actions', () => {
  test('an empty Replace does not clear an existing key', async () => {
    const fetcher = serve();
    const component = aiSettings();
    await component.init();
    await component.replaceCredential('openai');
    expect(component.credentials.openai.error).toContain('Enter');
    expect(fetcher.mock.calls.filter(([, options]) => options?.method === 'PUT')).toHaveLength(0);
  });

  test('Replace sends only that key and discards the input', async () => {
    const fetcher = serve();
    const component = aiSettings();
    await component.init();
    component.credentials.openai.value = 'new-secret';
    await component.replaceCredential('openai');
    expect(lastPayload(fetcher).values).toEqual({ ai_openai_api_key: 'new-secret' });
    expect(component.credentials.openai.value).toBe('');
  });

  test('Clear saves an explicit empty override while Reset removes it', async () => {
    const fetcher = serve();
    const component = aiSettings();
    await component.init();
    await component.clearCredential('openrouter');
    expect(lastPayload(fetcher)).toMatchObject({ values: { ai_openrouter_api_key: '' }, reset: [] });
    await component.resetCredential('openrouter');
    expect(lastPayload(fetcher)).toMatchObject({ values: {}, reset: ['ai_openrouter_api_key'] });
  });

  test('a failed replacement clears the submitted secret and reports a sanitized error', async () => {
    const fetcher = serve();
    const component = aiSettings();
    await component.init();
    fetcher.mockImplementation(async (_url: string, options?: RequestInit) => options?.method === 'PUT'
      ? Response.json({ error: 'Could not save settings.' }, { status: 500 }) : Response.json([]));
    component.credentials.anthropic.value = 'secret-that-must-be-cleared';
    await component.replaceCredential('anthropic');
    expect(component.credentials.anthropic.value).toBe('');
    expect(component.credentials.anthropic.error).toBe('Could not save settings.');
    expect(component.busy).toBe(false);
  });

  test('teardown discards every unsent credential', async () => {
    serve();
    const component = aiSettings();
    await component.init();
    component.credentials.deepseek.value = 'unsubmitted-key';
    component.destroy();
    expect(component.credentials.deepseek.value).toBe('');
  });
});

describe('AI settings generation runs', () => {
  test('loads the mode, turn cap, deadline and token budget for editing', async () => {
    const rows = settings();
    rows.find(row => row.key === 'ai_template_generation_mode').current = 'classic';
    rows.find(row => row.key === 'ai_template_run_deadline').current = 90e9;
    serve(rows);
    const component = aiSettings();
    await component.init();
    expect(component.run).toMatchObject({ mode: 'classic', maxTurns: '10', deadline: '90s', tokenBudget: '400000' });
  });

  test('saves the four settings together, as strings, and nothing else', async () => {
    const fetcher = serve();
    const component = aiSettings();
    await component.init();
    Object.assign(component.run, { mode: 'classic', maxTurns: '12', deadline: '8m', tokenBudget: '250000', reason: 'trial' });
    await component.saveRun();
    const payload = lastPayload(fetcher);
    expect(payload.values).toEqual({
      ai_template_generation_mode: 'classic',
      ai_template_max_turns: '12',
      ai_template_run_deadline: '8m',
      ai_template_run_token_budget: '250000',
    });
    expect(payload.reset).toEqual([]);
    expect(payload.reason).toBe('trial');
    expect(component.run.flash).toContain('Saved');
  });

  test('refuses values outside the server ranges before submitting', async () => {
    const fetcher = serve();
    const component = aiSettings();
    await component.init();
    for (const [field, value, text] of [['maxTurns', '21', '1 to 20'], ['maxTurns', '1.5', '1 to 20'], ['tokenBudget', '99999', '100000 to 2000000'], ['deadline', '', 'duration'], ['mode', 'fast', 'harness or classic']]) {
      const fresh = aiSettings();
      await fresh.init();
      (fresh.run as any)[field] = value;
      await fresh.saveRun();
      expect(fresh.run.error).toContain(text);
    }
    expect(fetcher.mock.calls.filter(([, options]) => options?.method === 'PUT')).toHaveLength(0);
    void component;
  });

  test('shows the server message for a deadline it rejects, keeping the draft', async () => {
    const fetcher = serve();
    const component = aiSettings();
    await component.init();
    fetcher.mockImplementation(async () => Response.json({ errors: [{ message: 'Run deadline must be between 30s and 15m.' }] }, { status: 400 }));
    component.run.deadline = '20m';
    await component.saveRun();
    expect(component.run.error).toBe('Run deadline must be between 30s and 15m.');
    expect(component.run.deadline).toBe('20m');
  });

  test('Reset feature on templates resets the run settings too and reloads them', async () => {
    const rows = settings();
    const fetcher = serve(rows);
    const component = aiSettings();
    await component.init();
    component.run.maxTurns = '3';
    await component.resetProfile('template');
    const payload = lastPayload(fetcher);
    for (const key of ['ai_template_generation_mode', 'ai_template_max_turns', 'ai_template_run_deadline', 'ai_template_run_token_budget']) {
      expect(payload.reset).toContain(key);
    }
    expect(component.run.maxTurns).toBe('10');
  });

  test('resetting the MRQL feature leaves the run settings alone', async () => {
    const fetcher = serve();
    const component = aiSettings();
    await component.init();
    await component.resetProfile('mrql');
    expect(lastPayload(fetcher).reset.some((key: string) => key.includes('max_turns'))).toBe(false);
  });
});

describe('custom provider endpoint', () => {
  test('offers the custom provider and loads its saved base URL', async () => {
    const rows = settings();
    rows.find(row => row.key === 'ai_custom_base_url').current = 'http://100.70.71.55:8080/v1';
    serve(rows);
    const component = aiSettings();
    await component.init();
    expect(component.providers.map(provider => provider.id)).toContain('custom');
    expect(component.endpoint.value).toBe('http://100.70.71.55:8080/v1');
    expect(component.endpoint.saved).toBe('http://100.70.71.55:8080/v1');
  });

  test('Save sends only the trimmed base URL', async () => {
    const fetcher = serve();
    const component = aiSettings();
    await component.init();
    component.endpoint.value = '  http://host:8080/v1  ';
    component.endpoint.reason = 'local model';
    await component.saveEndpoint();
    expect(lastPayload(fetcher)).toEqual({ values: { ai_custom_base_url: 'http://host:8080/v1' }, reset: [], reason: 'local model' });
    expect(component.endpoint.flash).toContain('Saved');
  });

  test('refuses a value that is not an http or https URL before submitting', async () => {
    const fetcher = serve();
    const component = aiSettings();
    await component.init();
    component.endpoint.value = 'host:8080/v1';
    await component.saveEndpoint();
    expect(component.endpoint.error).toContain('http');
    expect(fetcher.mock.calls.filter(([, options]) => options?.method === 'PUT')).toHaveLength(0);
  });

  test('Clear saves an empty base URL and Reset removes the override', async () => {
    const fetcher = serve();
    const component = aiSettings();
    await component.init();
    component.endpoint.value = '';
    await component.saveEndpoint();
    expect(lastPayload(fetcher).values).toEqual({ ai_custom_base_url: '' });
    await component.resetEndpoint();
    expect(lastPayload(fetcher)).toMatchObject({ values: {}, reset: ['ai_custom_base_url'] });
  });

  test('resetting a feature does not reset the base URL', async () => {
    const fetcher = serve();
    const component = aiSettings();
    await component.init();
    await component.resetProfile('template');
    expect(lastPayload(fetcher).reset).not.toContain('ai_custom_base_url');
  });

  test('the unavailable hint names what the custom provider needs', async () => {
    serve();
    const component = aiSettings();
    await component.init();
    expect(component.unavailableHint('custom')).toContain('base URL');
    expect(component.unavailableHint('openai')).toContain('key');
  });
});

describe('AI settings page integration', () => {
  test('announces settings:ai-ready once, with loaded true, after the views load', async () => {
    serve();
    const component: any = aiSettings();
    component.$dispatch = vi.fn();
    await component.init();
    expect(component.$dispatch).toHaveBeenCalledTimes(1);
    expect(component.$dispatch).toHaveBeenCalledWith('settings:ai-ready', { loaded: true });
  });

  test('announces settings:ai-ready with loaded false when loading fails', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ error: 'nope' }, { status: 500 })));
    const component: any = aiSettings();
    component.$dispatch = vi.fn();
    await component.init();
    expect(component.$dispatch).toHaveBeenCalledTimes(1);
    expect(component.$dispatch).toHaveBeenCalledWith('settings:ai-ready', { loaded: false });
  });

  test('announces once even when the effective-profile refresh fails after loading', async () => {
    const rows = settings();
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url.endsWith('/ai-profiles')) throw new Error('down');
      return Response.json(rows);
    }));
    const component: any = aiSettings();
    component.$dispatch = vi.fn();
    await component.init();
    expect(component.$dispatch).toHaveBeenCalledTimes(1);
  });

  test('cardChanged reads the overridden flag of the named keys', async () => {
    const rows = settings();
    rows.find(row => row.key === 'ai_mrql_provider').overridden = true;
    serve(rows);
    const component = aiSettings();
    await component.init();
    expect(component.cardChanged('ai_mrql_provider ai_template_provider')).toBe(true);
    expect(component.cardChanged('ai_template_provider ai_custom_base_url')).toBe(false);
    expect(component.cardChanged('')).toBe(false);
  });

  test('startupProfile and fieldStartupDefault come from boot defaults', async () => {
    const rows = settings();
    const provider = rows.find(row => row.key === 'ai_mrql_provider');
    provider.current = 'openai';
    rows.find(row => row.key === 'ai_mrql_deepseek_timeout').bootDefault = 60e9;
    serve(rows);
    const component = aiSettings();
    await component.init();
    expect(component.startupProfile('mrql')).toBe('DeepSeek / deepseek-flash');
    component.profiles.mrql.provider = 'deepseek';
    expect(component.fieldStartupDefault('mrql', '', 'timeout')).toBe('60s');
    expect(component.fieldStartupDefault('mrql', '', 'max_tokens')).toBe('0 (provider default)');
    expect(component.fieldStartupDefault('template', 'pair', 'model')).toBe('(none)');
    expect(component.timeoutEcho('90s')).toBe('= 1 minute 30 seconds');
    expect(component.timeoutEcho('0s')).toBe('= the provider default');
  });

  test('reset says startup defaults', async () => {
    serve();
    const component = aiSettings();
    await component.init();
    await component.resetProfile('mrql');
    expect(component.profiles.mrql.flash).toBe('Reset this feature to its startup defaults.');
  });
});

describe('requests from plugins', () => {
  // A server that has the cloud provider and the model at home set up for plugins.
  function configured(overrides: Record<string, string | number> = {}) {
    const rows = settings();
    const set = (key: string, value: string | number) => { rows.find(row => row.key === key).current = value; };
    rows.find(row => row.key === 'ai_openai_api_key').configured = true;
    rows.find(row => row.key === 'ai_anthropic_api_key').configured = true;
    set('ai_custom_base_url', 'http://nas.example.org:8080/v1');
    set('ai_plugin_openai_model', 'gpt-example');
    set('ai_plugin_custom_model', 'local-example');
    set('ai_plugin_provider', 'custom');
    for (const [key, value] of Object.entries(overrides)) set(key, value);
    return rows;
  }
  const ids = (component: any) => component.offerableProviders('plugin').map((provider: any) => provider.id);

  test('are off by default, which MRQL and templates cannot be', async () => {
    serve();
    const component = aiSettings();
    await component.init();
    expect(component.profiles.plugin).toMatchObject({ provider: 'off', model: '' });
    expect(component.providerChoices('plugin').map(provider => provider.id)).toEqual(['off', ...providers]);
    expect(component.providerChoices('mrql').map(provider => provider.id)).toEqual(providers);
    expect(component.startupProfile('plugin')).toBe('Off');
    expect(component.destinationsText('plugin')).toBe('Plugins can send to: nobody');
    expect(component.readinessText('plugin')).toContain('until you choose a provider');
  });

  test('missing plugin settings read as off, not as DeepSeek', async () => {
    serve(settings().filter(row => !row.key.startsWith('ai_plugin_')));
    const component = aiSettings();
    await component.init();
    expect(component.profiles.plugin.provider).toBe('off');
    expect(component.startupProfile('plugin')).toBe('Off');
  });

  test('Off is saved alone, without asking for a model', async () => {
    const fetcher = serve(configured());
    const component = aiSettings();
    await component.init();
    component.profiles.plugin.provider = 'off';
    component.selectProvider('plugin');
    await component.saveProfile('plugin');
    expect(component.profiles.plugin.error).toBe('');
    expect(lastPayload(fetcher).values).toEqual({ ai_plugin_provider: 'off' });
  });

  test('a provider needs a model, which is never implied', async () => {
    const fetcher = serve();
    const component = aiSettings();
    await component.init();
    component.profiles.plugin.provider = 'deepseek';
    component.selectProvider('plugin');
    await component.saveProfile('plugin');
    expect(component.profiles.plugin.error).toContain('model');
    expect(fetcher.mock.calls.filter(([, options]) => options?.method === 'PUT')).toHaveLength(0);
  });

  test('what the model reads is loaded and saved for each provider', async () => {
    const fetcher = serve(configured({ ai_plugin_openai_input: 'text' }));
    const component = aiSettings();
    await component.init();
    expect(component.profiles.plugin.input).toBe('images');
    component.profiles.plugin.provider = 'openai';
    component.selectProvider('plugin');
    expect(component.profiles.plugin.input).toBe('text');
    component.profiles.plugin.input = 'images_pdf';
    await component.saveProfile('plugin');
    expect(lastPayload(fetcher).values).toEqual({
      ai_plugin_provider: 'openai',
      ai_plugin_openai_model: 'gpt-example',
      ai_plugin_openai_max_tokens: '0',
      ai_plugin_openai_timeout: '0s',
      ai_plugin_openai_input: 'images_pdf',
      ai_plugin_also_offer: '',
      ai_plugin_allow_plain_http: '0',
    });
  });

  test('offers a tick only for other providers with a key and a plugin model', async () => {
    serve(configured());
    const component = aiSettings();
    await component.init();
    // Anthropic has a key and no plugin model; DeepSeek has neither.
    expect(ids(component)).toEqual(['openai']);
    component.profiles.plugin.provider = 'openai';
    component.selectProvider('plugin');
    expect(ids(component)).toEqual(['custom']);
    component.endpoint.saved = '';
    expect(ids(component)).toEqual([]);
  });

  test('a tick is saved, and one without a box is not kept', async () => {
    const fetcher = serve(configured({ ai_plugin_also_offer: 'anthropic, openai' }));
    const component = aiSettings();
    await component.init();
    expect(component.access.plugin.offer).toEqual(['anthropic', 'openai']);
    await component.saveProfile('plugin');
    expect(lastPayload(fetcher).values.ai_plugin_also_offer).toBe('openai');
    component.access.plugin.offer = [];
    await component.saveProfile('plugin');
    expect(lastPayload(fetcher).values.ai_plugin_also_offer).toBe('');
  });

  test('switching the provider in the form keeps the other edits of the plugin form', async () => {
    serve(configured());
    const component = aiSettings();
    await component.init();
    component.access.plugin.offer = ['openai'];
    component.access.plugin.allowPlainHTTP = true;
    component.profiles.plugin.provider = 'anthropic';
    component.selectProvider('plugin');
    expect(component.access.plugin).toEqual({ offer: ['openai'], allowPlainHTTP: true });
  });

  test('the line says who the server sends to, not what the form says', async () => {
    serve(configured(), { provider: 'custom', model: 'local-example', configured: true, maxTokens: 8192, timeout: '2m0s', destinations: [
      { provider: 'custom', label: 'your own model', model: 'local-example', host: 'nas.lan:8080' },
      { provider: 'openai', label: 'OpenAI', model: 'gpt-example', host: 'api.openai.com' },
    ] });
    const component = aiSettings();
    await component.init();
    component.access.plugin.offer = [];
    expect(component.destinationsText('plugin')).toBe('Plugins can send to: your own model (nas.lan:8080), OpenAI');
    expect(component.readinessText('plugin')).toBe('Ready for requests from plugins.');
    await component.saveProfile('plugin');
    expect(component.profiles.plugin.flash).toBe('Saved. Plugins can send to: your own model (nas.lan:8080), OpenAI.');
  });

  test('the plain-HTTP switch is saved with the form and read back from the server', async () => {
    const rows = configured();
    const fetcher = serve(rows);
    const component = aiSettings();
    await component.init();
    expect(component.plainHTTPAllowed()).toBe(false);
    component.access.plugin.allowPlainHTTP = true;
    // The warning beside it follows what is saved, not the box.
    expect(component.plainHTTPAllowed()).toBe(false);
    rows.find(row => row.key === 'ai_plugin_allow_plain_http').current = 1;
    await component.saveProfile('plugin');
    expect(lastPayload(fetcher).values.ai_plugin_allow_plain_http).toBe('1');
    expect(component.plainHTTPAllowed()).toBe(true);
    expect(component.access.plugin.allowPlainHTTP).toBe(true);
  });

  test('Reset takes the ticks and the switch back too, and no key', async () => {
    const rows = configured({ ai_plugin_also_offer: 'openai', ai_plugin_allow_plain_http: 1 });
    const fetcher = serve(rows);
    const component = aiSettings();
    await component.init();
    expect(component.access.plugin).toEqual({ offer: ['openai'], allowPlainHTTP: true });
    fetcher.mockImplementation(async (url: string) => Response.json(url.endsWith('/ai-profiles') ? {} : settings()));
    await component.resetProfile('plugin');
    const payload = lastPayload(fetcher);
    for (const key of ['ai_plugin_provider', 'ai_plugin_also_offer', 'ai_plugin_allow_plain_http', 'ai_plugin_openai_input']) {
      expect(payload.reset).toContain(key);
    }
    expect(payload.reset.every((key: string) => key.startsWith('ai_plugin_'))).toBe(true);
    expect(component.profiles.plugin.provider).toBe('off');
    expect(component.access.plugin).toEqual({ offer: [], allowPlainHTTP: false });
  });
});

describe('the assistant', () => {
  function configured(overrides: Record<string, string | number> = {}) {
    const rows = settings();
    const set = (key: string, value: string | number) => { rows.find(row => row.key === key).current = value; };
    rows.find(row => row.key === 'ai_openai_api_key').configured = true;
    rows.find(row => row.key === 'ai_anthropic_api_key').configured = true;
    set('ai_assistant_openai_model', 'gpt-example');
    set('ai_assistant_anthropic_model', 'claude-example');
    set('ai_assistant_provider', 'openai');
    for (const [key, value] of Object.entries(overrides)) set(key, value);
    return rows;
  }
  const names = (component: any) => component.access.assistant.tags.map((tag: any) => tag.Name);
  // What the tag picker reports after a choice: the whole selection.
  const pick = (component: any, tags: any[]) => component.setAssistantTags({ current: tags.map(raw => ({ key: raw.ID, label: raw.Name, raw })) });

  test('is off by default and hides the chat', async () => {
    serve();
    const component = aiSettings();
    await component.init();
    expect(component.features.at(-1)).toEqual({ id: 'assistant', label: 'Assistant' });
    expect(component.profiles.assistant).toMatchObject({ provider: 'off', model: '' });
    expect(component.providerChoices('assistant').map(provider => provider.id)).toEqual(['off', ...providers]);
    expect(component.startupProfile('assistant')).toBe('Off');
    expect(component.readinessText('assistant')).toBe('The chat is hidden until you choose a provider.');
    expect(component.destinationsText('assistant')).toBe('Chats can go to: nobody');
    expect(component.access.assistant).toEqual({ offer: [], allTags: false, tags: [] });
  });

  test('is saved with its ticks and tags, and with nothing of plugins', async () => {
    const destinations = [{ provider: 'openai', label: 'OpenAI' }, { provider: 'anthropic', label: 'Anthropic' }];
    const fetcher = serve(configured(), off, { provider: 'openai', model: 'gpt-example', configured: true, destinations });
    const component = aiSettings();
    await component.init();
    expect(component.offerableProviders('assistant').map(provider => provider.id)).toEqual(['anthropic']);
    expect(component.offerableProviders('plugin')).toEqual([]);
    component.access.assistant.offer = ['anthropic'];
    pick(component, [{ ID: 7, Name: 'Recipes' }, { ID: 3, Name: 'Travel' }]);
    await component.saveProfile('assistant');
    expect(lastPayload(fetcher).values).toEqual({
      ai_assistant_provider: 'openai',
      ai_assistant_openai_model: 'gpt-example',
      ai_assistant_openai_max_tokens: '0',
      ai_assistant_openai_timeout: '0s',
      ai_assistant_openai_input: 'images_pdf',
      ai_assistant_also_offer: 'anthropic',
      ai_assistant_all_tags: '0',
      ai_assistant_tags: '7,3',
    });
    expect(component.profiles.assistant.flash).toBe('Saved. Chats can go to: OpenAI, Anthropic.');
    expect(component.readinessText('assistant')).toBe('Ready to chat.');
  });

  test('a tick of one feature is not a tick of the other', async () => {
    serve(configured({ ai_plugin_also_offer: 'openai' }));
    const component = aiSettings();
    await component.init();
    expect(component.access.plugin.offer).toEqual(['openai']);
    expect(component.access.assistant.offer).toEqual([]);
  });

  test('all tag names can be switched on and off, and the allow list stays', async () => {
    const rows = configured({ ai_assistant_tags: '7' });
    const fetcher = serve(rows, off, off, { 7: 'Recipes' });
    const component = aiSettings();
    await component.init();
    component.access.assistant.allTags = true;
    rows.find(row => row.key === 'ai_assistant_all_tags').current = 1;
    await component.saveProfile('assistant');
    expect(lastPayload(fetcher).values).toMatchObject({ ai_assistant_all_tags: '1', ai_assistant_tags: '7' });
    expect(component.access.assistant.allTags).toBe(true);
    component.access.assistant.allTags = false;
    rows.find(row => row.key === 'ai_assistant_all_tags').current = 0;
    await component.saveProfile('assistant');
    expect(lastPayload(fetcher).values).toMatchObject({ ai_assistant_all_tags: '0', ai_assistant_tags: '7' });
    expect(component.access.assistant.allTags).toBe(false);
  });

  test('a saved tag that is gone is shown as deleted and can be taken out', async () => {
    const fetcher = serve(configured({ ai_assistant_tags: '7, 12' }), off, off, { 7: 'Recipes' });
    const component = aiSettings();
    await component.init();
    await vi.waitFor(() => expect(names(component)).toEqual(['Recipes', 'Tag #12 (deleted)']));
    await component.saveProfile('assistant');
    expect(lastPayload(fetcher).values.ai_assistant_tags).toBe('7,12');
    pick(component, [{ ID: 7, Name: 'Recipes' }]);
    await component.saveProfile('assistant');
    expect(lastPayload(fetcher).values.ai_assistant_tags).toBe('7');
  });

  test('tags whose names cannot be loaded keep their numbers and are not lost', async () => {
    const fetcher = serve(configured({ ai_assistant_tags: '7' }));
    const answer = fetcher.getMockImplementation()!;
    fetcher.mockImplementation(async (url: string, options?: RequestInit) => url.startsWith('/v1/entity-picker/')
      ? new Response('', { status: 500 }) : answer(url, options));
    const component = aiSettings();
    await component.init();
    await vi.waitFor(() => expect(component.tagNamesError).toBe('Could not load the names of these tags.'));
    expect(names(component)).toEqual(['Tag #7']);
    await component.saveProfile('assistant');
    expect(lastPayload(fetcher).values.ai_assistant_tags).toBe('7');
  });

  test('a tag taken out while the names load stays out', async () => {
    const fetcher = serve(configured({ ai_assistant_tags: '7,3' }), off, off, { 7: 'Recipes', 3: 'Travel' });
    const answer = fetcher.getMockImplementation()!;
    let sendNames!: () => void;
    const held = new Promise<void>(resolve => { sendNames = resolve; });
    fetcher.mockImplementation(async (url: string, options?: RequestInit) => {
      if (url.startsWith('/v1/entity-picker/')) await held;
      return answer(url, options);
    });
    const component = aiSettings();
    await component.init();
    expect(names(component)).toEqual(['Tag #7', 'Tag #3']);
    pick(component, [{ ID: 3, Name: 'Tag #3' }]);
    sendNames();
    await vi.waitFor(() => expect(names(component)).toEqual(['Travel']));
  });

  test('Off is saved alone and says that the chat is hidden', async () => {
    const fetcher = serve(configured());
    const component = aiSettings();
    await component.init();
    component.profiles.assistant.provider = 'off';
    component.selectProvider('assistant');
    await component.saveProfile('assistant');
    expect(lastPayload(fetcher).values).toEqual({ ai_assistant_provider: 'off' });
    expect(component.profiles.assistant.flash).toBe('Saved. The chat is hidden.');
  });

  test('Reset takes the ticks and the tag settings back too', async () => {
    const fetcher = serve(configured({ ai_assistant_also_offer: 'anthropic', ai_assistant_all_tags: 1, ai_assistant_tags: '7' }), off, off, { 7: 'Recipes' });
    const component = aiSettings();
    await component.init();
    await vi.waitFor(() => expect(names(component)).toEqual(['Recipes']));
    fetcher.mockImplementation(async (url: string) => Response.json(url.endsWith('/ai-profiles') ? {} : settings()));
    await component.resetProfile('assistant');
    const { reset } = lastPayload(fetcher);
    for (const key of ['ai_assistant_provider', 'ai_assistant_also_offer', 'ai_assistant_all_tags', 'ai_assistant_tags', 'ai_assistant_openai_input']) {
      expect(reset).toContain(key);
    }
    expect(reset.every((key: string) => key.startsWith('ai_assistant_'))).toBe(true);
    expect(component.access.assistant).toEqual({ offer: [], allTags: false, tags: [] });
  });
});
