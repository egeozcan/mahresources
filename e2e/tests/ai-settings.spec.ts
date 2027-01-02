import type { Page } from '@playwright/test';
import { test, expect } from '../fixtures/base.fixture';
import { expectComponentNoViolations } from '../helpers/accessibility/axe-helper';

test.describe('runtime AI settings', () => {
  test.beforeEach(async ({ request }) => {
    const views = await (await request.get('/v1/admin/settings')).json();
    const response = await request.put('/v1/admin/settings', {
      data: { values: {}, reset: views.filter((view: any) => view.group === 'ai').map((view: any) => view.key) },
    });
    expect(response.ok()).toBeTruthy();
  });

  test.afterEach(async ({ request }) => {
    const views = await (await request.get('/v1/admin/settings')).json();
    const response = await request.put('/v1/admin/settings', {
      data: { values: {}, reset: views.filter((view: any) => view.group === 'ai').map((view: any) => view.key) },
    });
    expect(response.ok()).toBeTruthy();
  });

  test('replaces a key with Enter, persists only its status, and distinguishes clear from reset', async ({ page, request }) => {
    const secret = `fake-key-for-e2e-${Date.now()}`;
    await page.goto('/admin/settings');
    const key = page.getByTestId('ai-key-openai');
    const input = key.getByLabel('New API key');
    await expect(input).toBeEnabled();
    await input.fill(secret);
    await input.press('Enter');
    await expect(key.getByRole('status')).toContainText('Key replaced.');
    await expect(input).toBeFocused();
    await expect(input).toHaveValue('');
    await expect(page.getByTestId('ai-key-openai-status')).toHaveText('Key configured');

    const listResponse = await request.get('/v1/admin/settings');
    const json = await listResponse.text();
    expect(json).not.toContain(secret);
    const view = JSON.parse(json).find((entry: any) => entry.key === 'ai_openai_api_key');
    expect(view).toMatchObject({ secret: true, configured: true, current: null, bootDefault: null, overridden: true });

    await page.reload();
    await expect(page.getByTestId('ai-key-openai-status')).toHaveText('Key configured');
    await expect(input).toHaveValue('');
    expect(await page.content()).not.toContain(secret);
    await expect(page.getByTestId('setting-row-ai_openai_api_key')).toHaveCount(0);
    await key.getByRole('button', { name: 'Replace key', exact: true }).click();
    await expect(key.getByRole('status')).toContainText('Enter a new API key');
    await expect(page.getByTestId('ai-key-openai-status')).toHaveText('Key configured');

    await key.getByRole('button', { name: 'Clear key', exact: true }).click();
    await expect(key.getByRole('status')).toContainText('Key cleared.');
    await expect(page.getByTestId('ai-key-openai-status')).toHaveText('No key configured');
    const cleared = (await (await request.get('/v1/admin/settings')).json()).find((entry: any) => entry.key === 'ai_openai_api_key');
    expect(cleared).toMatchObject({ configured: false, overridden: true });

    await key.getByRole('button', { name: 'Reset key', exact: true }).click();
    await expect(key.getByRole('status')).toContainText('Key reset to the environment fallback.');
    const reset = (await (await request.get('/v1/admin/settings')).json()).find((entry: any) => entry.key === 'ai_openai_api_key');
    expect(reset.overridden).toBe(false);
    expect(reset.configured).toBe(reset.bootConfigured);
  });

  test('the custom provider is ready with a base URL and model and no key', async ({ page, request }) => {
    await page.goto('/admin/settings');
    const endpoint = page.getByTestId('ai-custom-endpoint');
    const baseURL = endpoint.getByLabel('Base URL', { exact: true });
    await expect(baseURL).toBeEnabled();

    await baseURL.fill('http://user:secret@llm.invalid:8080/v1');
    await baseURL.press('Enter');
    await expect(endpoint.getByRole('status')).toContainText('user info');
    await expect(baseURL).toHaveValue('http://user:secret@llm.invalid:8080/v1');

    await baseURL.fill('http://llm.invalid:8080/v1');
    await baseURL.press('Enter');
    await expect(endpoint.getByRole('status')).toContainText('Saved. New requests use this endpoint.');
    await expect(baseURL).toBeFocused();
    const saved = (await (await request.get('/v1/admin/settings')).json()).find((entry: any) => entry.key === 'ai_custom_base_url');
    expect(saved).toMatchObject({ current: 'http://llm.invalid:8080/v1', overridden: true });

    const profile = page.getByTestId('ai-template-profile');
    await profile.getByLabel('Provider', { exact: true }).selectOption('custom');
    const model = profile.getByLabel('Model ID', { exact: true });
    await model.fill('qwen4');
    await model.press('Enter');
    await expect(profile.getByRole('status')).toContainText('Saved. New generation requests use this profile.');
    const effective = page.getByTestId('ai-template-effective');
    await expect(effective).toContainText('OpenAI-compatible (custom endpoint)');
    await expect(effective).toContainText('Ready to generate.');

    await endpoint.getByRole('button', { name: 'Reset base URL', exact: true }).click();
    await expect(endpoint.getByRole('status')).toContainText('Base URL reset.');
    await expect(baseURL).toHaveValue('');
    await expect(effective).toContainText('Unavailable until the custom provider has a base URL and model.');
  });

  test('saves a profile with Enter and restores each provider’s saved model', async ({ page, request }) => {
    const seed = await request.put('/v1/admin/settings', {
      data: { values: { ai_mrql_openai_model: 'openai-saved-model', ai_mrql_deepseek_model: 'deepseek-saved-model' } },
    });
    expect(seed.ok()).toBeTruthy();
    await page.goto('/admin/settings');
    const profile = page.getByTestId('ai-mrql-profile');
    const provider = profile.getByLabel('Provider', { exact: true });
    const model = profile.getByLabel('Model ID', { exact: true });
    await expect(provider).toBeEnabled();
    await provider.selectOption('openai');
    await expect(model).toHaveValue('openai-saved-model');
    await model.fill('openai-new-model');
    await model.press('Enter');
    await expect(profile.getByRole('status')).toContainText('Saved. New generation requests use this profile.');
    await expect(model).toBeFocused();

    const afterSave = await (await request.get('/v1/admin/settings')).json();
    expect(afterSave.find((entry: any) => entry.key === 'ai_mrql_provider').current).toBe('openai');
    expect(afterSave.find((entry: any) => entry.key === 'ai_mrql_openai_model').current).toBe('openai-new-model');
    expect(afterSave.find((entry: any) => entry.key === 'ai_template_provider').current).toBe('deepseek');

    await page.reload();
    await expect(provider).toHaveValue('openai');
    await expect(model).toHaveValue('openai-new-model');
    await provider.selectOption('deepseek');
    await expect(model).toHaveValue('deepseek-saved-model');
    await provider.selectOption('openai');
    await expect(model).toHaveValue('openai-new-model');

    await profile.getByRole('button', { name: 'Reset feature' }).click();
    await expect(profile.getByRole('status')).toContainText('Reset this feature to its startup defaults.');
    await expect(provider).toHaveValue('deepseek');
    const afterReset = await (await request.get('/v1/admin/settings')).json();
    expect(afterReset.filter((entry: any) => entry.key.startsWith('ai_mrql_')).every((entry: any) => !entry.overridden)).toBe(true);
  });

  test('persists template call overrides and rejects an excessive token limit inline', async ({ page, request }) => {
    await page.goto('/admin/settings');
    const profile = page.getByTestId('ai-template-profile');
    await expect(profile.getByLabel('Provider', { exact: true })).toBeEnabled();
    await profile.getByLabel('Provider', { exact: true }).selectOption('anthropic');
    await profile.getByLabel('Model ID', { exact: true }).fill('claude-example');
    await profile.locator('summary').click();
    await profile.locator('#ai-template-pair-model').fill('claude-pair-example');
    await profile.locator('#ai-template-pair-tokens').fill('9000');
    await profile.locator('#ai-template-pair-timeout').fill('90s');
    await profile.getByRole('button', { name: 'Save profile' }).click();
    await expect(profile.getByRole('status')).toContainText('Saved.');

    const saved = await (await request.get('/v1/admin/settings')).json();
    expect(saved.find((entry: any) => entry.key === 'ai_template_anthropic_pair_model').current).toBe('claude-pair-example');
    expect(saved.find((entry: any) => entry.key === 'ai_template_anthropic_pair_max_tokens').current).toBe(9000);
    expect(saved.find((entry: any) => entry.key === 'ai_template_anthropic_pair_timeout').current).toBe(90e9);
    await expect(page.getByTestId('ai-template-effective')).toContainText('claude-pair-example');
    await expect(page.getByTestId('ai-template-effective')).toContainText('9000 tokens; 1m30s; model default reasoning');

    await profile.getByLabel('Default output token limit', { exact: true }).fill('65537');
    await profile.getByRole('button', { name: 'Save profile' }).click();
    await expect(profile.getByRole('status')).toContainText('0 to 65536');
    const unchanged = await (await request.get('/v1/admin/settings')).json();
    expect(unchanged.find((entry: any) => entry.key === 'ai_template_anthropic_max_tokens').current).toBe(0);
  });

  test('plugins are off until a provider is chosen, also with a key and a plugin model', async ({ page, request }) => {
    const seed = await request.put('/v1/admin/settings', {
      data: { values: { ai_openai_api_key: 'fake-key-for-e2e', ai_plugin_openai_model: 'openai-example' } },
    });
    expect(seed.ok()).toBeTruthy();
    await page.goto('/admin/settings');
    const profile = page.getByTestId('ai-plugin-profile');
    const provider = profile.getByLabel('Provider', { exact: true });
    await expect(provider).toBeEnabled();
    await expect(provider).toHaveValue('off');
    await expect(page.getByTestId('ai-plugin-destinations')).toHaveText('Plugins can send to: nobody');
    await expect(profile.getByLabel('Model ID', { exact: true })).toBeHidden();
    await expect(profile.getByLabel('Also over plain HTTP')).toBeHidden();
    // Off is a choice for plugins alone.
    await expect(page.getByTestId('ai-mrql-profile').getByLabel('Provider', { exact: true }).locator('option[value="off"]')).toHaveCount(0);

    await provider.selectOption('openai');
    await profile.getByLabel('What this model can read').selectOption('images');
    const model = profile.getByLabel('Model ID', { exact: true });
    await expect(model).toHaveValue('openai-example');
    await model.press('Enter');
    await expect(profile.getByRole('status')).toContainText('Saved. Plugins can send to: OpenAI.');
    await expect(page.getByTestId('ai-plugin-destinations')).toHaveText('Plugins can send to: OpenAI');
    await page.reload();
    await expect(provider).toHaveValue('openai');
    await expect(profile.getByLabel('What this model can read')).toHaveValue('images');

    await provider.selectOption('off');
    await profile.getByRole('button', { name: 'Save profile' }).click();
    await expect(profile.getByRole('status')).toContainText('Saved. Plugins cannot ask an AI.');
    await expect(page.getByTestId('ai-plugin-destinations')).toHaveText('Plugins can send to: nobody');
  });

  test('a provider beside the chosen one is on offer only while it is ticked', async ({ page, request }) => {
    const seed = await request.put('/v1/admin/settings', {
      data: {
        values: {
          ai_openai_api_key: 'fake-key-for-e2e', ai_plugin_openai_model: 'openai-example',
          ai_anthropic_api_key: 'fake-key-for-e2e', // no plugin model
          ai_custom_base_url: 'http://llm.invalid:8080/v1', ai_plugin_custom_model: 'local-example',
          ai_plugin_provider: 'custom',
        },
      },
    });
    expect(seed.ok()).toBeTruthy();
    await page.goto('/admin/settings');
    const profile = page.getByTestId('ai-plugin-profile');
    const line = page.getByTestId('ai-plugin-destinations');
    await expect(profile.getByLabel('Provider', { exact: true })).toHaveValue('custom');
    await expect(line).toHaveText('Plugins can send to: the model at llm.invalid');
    const offer = profile.getByRole('group', { name: 'Also let people send to' });
    await expect(offer.getByRole('checkbox')).toHaveCount(1);
    const openai = offer.getByRole('checkbox', { name: 'OpenAI, openai-example' });
    await expect(openai).not.toBeChecked();

    await openai.focus();
    await page.keyboard.press('Space');
    await expect(openai).toBeChecked();
    // The line is what holds on the server, so it waits for the save.
    await expect(line).toHaveText('Plugins can send to: the model at llm.invalid');
    await profile.getByRole('button', { name: 'Save profile' }).click();
    await expect(line).toHaveText('Plugins can send to: the model at llm.invalid, OpenAI');

    await page.reload();
    await expect(openai).toBeChecked();
    await openai.uncheck();
    await profile.getByRole('button', { name: 'Save profile' }).click();
    await expect(line).toHaveText('Plugins can send to: the model at llm.invalid');
    const saved = await (await request.get('/v1/admin/settings')).json();
    expect(saved.find((entry: any) => entry.key === 'ai_plugin_also_offer').current).toBe('');
  });

  test('the assistant is set up with a tag it may see, and a deleted tag can be taken out', async ({ page, request, apiClient }) => {
    const suffix = Date.now();
    const recipes = await apiClient.createTag(`Recipes ${suffix}`);
    const gone = await apiClient.createTag(`Gone ${suffix}`);
    const seed = await request.put('/v1/admin/settings', {
      data: {
        values: {
          ai_openai_api_key: 'fake-key-for-e2e', ai_assistant_openai_model: 'openai-example',
          ai_anthropic_api_key: 'fake-key-for-e2e', ai_assistant_anthropic_model: 'claude-example',
          ai_assistant_tags: String(gone.ID),
        },
      },
    });
    expect(seed.ok()).toBeTruthy();
    await apiClient.deleteTag(gone.ID);
    const saved = async (key: string) => (await (await request.get('/v1/admin/settings')).json()).find((entry: any) => entry.key === key).current;

    await page.goto('/admin/settings');
    const profile = page.getByTestId('ai-assistant-profile');
    const provider = profile.getByLabel('Provider', { exact: true });
    await expect(provider).toBeEnabled();
    await expect(provider).toHaveValue('off');
    await expect(provider).toHaveAccessibleDescription('People can chat with this model about items they add to a chat. It reads nothing else in the library. The provider bills your key.');
    await expect(page.getByTestId('ai-assistant-effective')).toContainText('The chat is hidden until you choose a provider.');
    const names = profile.getByRole('group', { name: 'Tag names' });
    await expect(names).toBeHidden();

    await provider.selectOption('openai');
    await expect(profile.getByLabel('Model ID', { exact: true })).toHaveValue('openai-example');
    await expect(profile.getByLabel('Also over plain HTTP')).toHaveCount(0);
    await profile.getByRole('group', { name: 'Also let people send to' }).getByRole('checkbox', { name: 'Anthropic, claude-example' }).check();

    const allTags = names.getByLabel('Let the assistant see the names of all tags');
    const picker = names.getByRole('combobox', { name: 'Tags it may always see and suggest' });
    await expect(allTags).not.toBeChecked();
    await names.getByRole('button', { name: `Remove Tag #${gone.ID} (deleted)` }).click();
    await expect(names.getByRole('button', { name: 'Browse Tags it may always see and suggest' })).toBeEnabled();
    await picker.fill(`Recipes ${suffix}`);
    await page.getByRole('option', { name: `Recipes ${suffix}` }).click();
    await expect(names.getByRole('button', { name: `Remove Recipes ${suffix}` })).toBeVisible();
    await profile.getByRole('button', { name: 'Save profile' }).click();
    await expect(profile.getByTestId('ai-assistant-destinations')).toHaveText('Chats can go to: OpenAI, Anthropic');
    await expect(profile.getByText('Saved. Chats can go to: OpenAI, Anthropic.')).toBeVisible();
    await expect(page.getByTestId('ai-assistant-effective')).toContainText('Ready to chat.');
    expect(await saved('ai_assistant_tags')).toBe(String(recipes.ID));
    expect(await saved('ai_assistant_also_offer')).toBe('anthropic');

    await page.reload();
    await expect(provider).toHaveValue('openai');
    await expect(names.getByRole('button', { name: /^Remove / })).toHaveCount(1);
    await expect(names.getByRole('button', { name: `Remove Recipes ${suffix}` })).toBeVisible();
    await expectComponentNoViolations(page, '#ai-assistant');

    // With all names the list is out of use, and it is still there afterwards.
    await allTags.check();
    await expect(picker).toBeHidden();
    await profile.getByRole('button', { name: 'Save profile' }).click();
    await expect(profile.getByText('Saved. Chats can go to')).toBeVisible();
    expect(await saved('ai_assistant_all_tags')).toBe(1);
    expect(await saved('ai_assistant_tags')).toBe(String(recipes.ID));
    await page.reload();
    await expect(allTags).toBeChecked();
    await allTags.uncheck();
    await expect(names.getByRole('button', { name: `Remove Recipes ${suffix}` })).toBeVisible();
    await apiClient.deleteTag(recipes.ID);
  });

  // A browser sends no Sec-Fetch-* headers to an http address other than
  // localhost, where these tests run, so the page is fetched without them.
  async function serveWithoutSecFetch(page: Page) {
    await page.route('**/admin/settings', async route => {
      if (route.request().resourceType() !== 'document') return route.fallback();
      const headers = Object.fromEntries(Object.entries(await route.request().allHeaders())
        .filter(([name]) => !name.startsWith('sec-fetch-') && !name.startsWith(':')));
      await route.fulfill({ response: await route.fetch({ headers }) });
    });
  }

  test('the card says why plugins cannot ask from here, until the plain-HTTP switch is on', async ({ page, request }) => {
    const sentence = 'You are here without a secure connection. Plugins cannot ask an AI from here until this is https or the switch is on.';
    const seed = await request.put('/v1/admin/settings', {
      data: { values: { ai_openai_api_key: 'fake-key-for-e2e', ai_plugin_openai_model: 'openai-example', ai_plugin_provider: 'openai' } },
    });
    expect(seed.ok()).toBeTruthy();
    await page.goto('/admin/settings');
    const profile = page.getByTestId('ai-plugin-profile');
    const box = profile.getByLabel('Also over plain HTTP');
    await expect(box).toBeVisible();
    await expect(box).not.toBeChecked();
    await expect(box).toHaveAccessibleDescription(/^A plugin written to do so could then send without anybody pressing Send\./);
    await expect(page.getByText(sentence)).toHaveCount(0);

    await serveWithoutSecFetch(page);
    await page.goto('/admin/settings');
    await expect(page.getByText(sentence)).toBeVisible();
    await expect(box).toHaveAccessibleDescription(new RegExp(`permission\\. ${sentence.replaceAll('.', '\\.')}$`));
    await box.check();
    await expect(page.getByText(sentence)).toBeVisible();
    await profile.getByRole('button', { name: 'Save profile' }).click();
    await expect(profile.getByRole('status')).toContainText('Saved.');
    await expect(page.getByText(sentence)).toBeHidden();
    await expect(box).toHaveAccessibleDescription(/this permission\.$/);
    const saved = await (await request.get('/v1/admin/settings')).json();
    expect(saved.find((entry: any) => entry.key === 'ai_plugin_allow_plain_http').current).toBe(1);
  });
});
