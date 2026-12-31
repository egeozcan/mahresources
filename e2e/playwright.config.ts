import { defineConfig, devices } from '@playwright/test';

export default defineConfig({
  testDir: './tests',
  fullyParallel: false, // Tests within a file run sequentially (they share state)
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 4 : 2,
  workers: process.env.CI ? 1 : 4,
  timeout: 60000,
  reporter: [
    ['list'],
    ['html', { outputFolder: 'playwright-report' }],
    ['json', { outputFile: 'test-results/results.json' }],
  ],
  use: {
    // Fallback only — each worker overrides baseURL via the workerServer fixture
    baseURL: process.env.BASE_URL || 'http://localhost:8181',
    trace: 'on-first-retry',
    screenshot: 'only-on-failure',
    video: 'retain-on-failure',
    actionTimeout: 10000,
    navigationTimeout: 15000,
  },
  expect: {
    timeout: 10000,
  },
  projects: [
    {
      // All browser tests — no project dependencies needed because each worker
      // gets its own ephemeral server (zero cross-worker DB contention).
      // Auth specs are excluded here; they need an auth-enabled server and run
      // under the dedicated `auth` project below.
      name: 'default',
      use: { ...devices['Desktop Chrome'] },
      testIgnore: ['**/cli/**', '**/auth/**', '**/note-apps-frame-engines.spec.ts', '**/note-editing-text-engines.spec.ts', '**/plugin-agent-engines.spec.ts'],
    },
    {
      // Per-role RBAC browser specs. Each worker starts its own auth-enabled
      // ephemeral server (see auth.fixture.ts) with a bootstrapped admin.
      name: 'auth',
      testDir: './tests/auth',
      fullyParallel: false,
      use: { ...devices['Desktop Chrome'] },
      workers: process.env.CI ? 1 : 2,
    },
    {
      name: 'cli',
      testDir: './tests/cli',
      // cli-doctest.spec.ts lives in this directory, so without the exclusion it
      // belongs to this project AND to the cli-doctest project below, and runs
      // twice in any run that selects both. It is the expensive one to double:
      // two check-examples passes over the whole CLI docs tree. Same idiom the
      // default project uses above, for the same reason.
      testIgnore: ['**/cli-doctest.spec.ts'],
      fullyParallel: false,
      use: {},
      workers: process.env.CI ? 1 : 2,
    },
    {
      name: 'cli-doctest',
      testMatch: /cli-doctest\.spec\.ts/,
      fullyParallel: false,
      use: {},
      workers: 1,
    },
    // Firefox and WebKit run only the frame canary, the keyboard RSVP flow and
    // a plugin's request to an AI (sandboxed-frame behaviour differs most
    // between engines). The specs launch both engines themselves, so one
    // project covers them. Opt in with
    // PW_ENGINES=1 so a normal run needs no extra browsers installed; run it
    // with `npx playwright install firefox webkit` then
    // `PW_ENGINES=1 npx playwright test --project=engines`.
    ...(process.env.PW_ENGINES === '1'
      ? [
          {
            name: 'engines',
            testMatch: /(note-apps-frame-engines|note-editing-text-engines|plugin-agent-engines)\.spec\.ts/,
            fullyParallel: false,
            workers: 1,
            use: {},
          },
        ]
      : []),
    // The lightbox media specs (tests/lightbox/media-*.spec.ts) also run in Firefox and WebKit. Unlike
    // `engines` above, these use the normal per-worker ephemeral server fixtures, so they need the
    // same build as the default project. Opt in with PW_MEDIA_ENGINES=1 after
    // `npx playwright install firefox webkit`:
    //   PW_MEDIA_ENGINES=1 npx playwright test --project=media-firefox --project=media-webkit
    ...(process.env.PW_MEDIA_ENGINES === '1'
      ? [
          { name: 'media-firefox', testMatch: /lightbox\/media-.*\.spec\.ts/, fullyParallel: false, use: { ...devices['Desktop Firefox'] } },
          { name: 'media-webkit', testMatch: /lightbox\/media-.*\.spec\.ts/, fullyParallel: false, use: { ...devices['Desktop Safari'] } },
        ]
      : []),
  ],
});
