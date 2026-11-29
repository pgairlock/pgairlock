// Plain Playwright for what the e2e runner does not cover: storageState per
// role, the axe accessibility scan and the screen recording of the approval flow.
import { defineConfig } from '@playwright/test';

const baseURL = process.env.E2E_BASE_URL ?? 'http://127.0.0.1:8081';

export default defineConfig({
  testDir: 'playwright',
  outputDir: 'test-results',
  reporter: [['list'], ['html', { open: 'never', outputFolder: 'playwright-report' }]],
  use: { baseURL, trace: 'retain-on-failure' },
  projects: [
    { name: 'setup', testMatch: /auth\.setup\.ts$/ },
    { name: 'a11y', testMatch: /a11y\.spec\.ts$/, dependencies: ['setup'], use: { storageState: '.auth/dba.json' } },
    {
      name: 'recording',
      testMatch: /recording\.spec\.ts$/,
      dependencies: ['setup'],
      use: { storageState: '.auth/dba.json', video: { mode: 'on', size: { width: 1280, height: 800 } }, viewport: { width: 1280, height: 800 } },
    },
  ],
});
