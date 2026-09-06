import { defineConfig, devices } from '@playwright/test';
import { nxE2EPreset } from '@nx/playwright/preset';
import { workspaceRoot } from '@nx/devkit';

// For CI, you may want to set BASE_URL to the deployed application.
// Keep the app separate from the local Sneat Go HTTPS listener on port 4300.
const baseURL = process.env['BASE_URL'] || 'http://localhost:4212';
const parsedBaseURL = new URL(baseURL);
const isLocal = ['localhost', '127.0.0.1'].includes(parsedBaseURL.hostname);
const webServer =
  process.env['E2E_SKIP_WEBSERVER'] || !isLocal
    ? undefined
    : {
        command: `pnpm exec nx run splitus-app:serve -- --host=127.0.0.1 --port=${parsedBaseURL.port || '80'}`,
        url: baseURL,
        reuseExistingServer: true,
        cwd: workspaceRoot,
        timeout: 180_000,
      };
const runAuthenticatedJourney = process.env['SPLITUS_E2E_LIVE'] === '1';
const authenticatedJourney = /@authenticated/;

/**
 * Read environment variables from file.
 * https://github.com/motdotla/dotenv
 */
// require('dotenv').config();

/**
 * See https://playwright.dev/docs/test-configuration.
 */
export default defineConfig({
  ...nxE2EPreset(__filename, { testDir: './src' }),
  /* Shared settings for all the projects below. See https://playwright.dev/docs/api/class-testoptions. */
  use: {
    baseURL,
    /* Collect trace when retrying the failed test. See https://playwright.dev/docs/trace-viewer */
    trace: 'on-first-retry',
    screenshot: 'only-on-failure',
    video: 'retain-on-failure',
  },
  /* Run your local dev server before starting the tests */
  webServer,
  projects: [
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'] },
      grepInvert: authenticatedJourney,
    },

    {
      name: 'firefox',
      use: { ...devices['Desktop Firefox'] },
      grepInvert: authenticatedJourney,
    },

    {
      name: 'webkit',
      use: { ...devices['Desktop Safari'] },
      grepInvert: authenticatedJourney,
    },

    ...(runAuthenticatedJourney
      ? [
          {
            name: 'authenticated-chromium',
            use: { ...devices['Desktop Chrome'] },
            grep: authenticatedJourney,
          },
        ]
      : []),

    // Uncomment for mobile browsers support
    /* {
      name: 'Mobile Chrome',
      use: { ...devices['Pixel 5'] },
    },
    {
      name: 'Mobile Safari',
      use: { ...devices['iPhone 12'] },
    }, */

    // Uncomment for branded browsers
    /* {
      name: 'Microsoft Edge',
      use: { ...devices['Desktop Edge'], channel: 'msedge' },
    },
    {
      name: 'Google Chrome',
      use: { ...devices['Desktop Chrome'], channel: 'chrome' },
    } */
  ],
});
