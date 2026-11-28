// User-path browser tests (e2e, *.e2e.ts). The server is the E2E test server
// (e2e/server, real API + embedded console + fake engine) on E2E_BASE_URL.
import type { E2EConfig } from 'e2e';
import { web } from '@e2e-dev/web';

const url = process.env.E2E_BASE_URL ?? 'http://127.0.0.1:8081';
const password = process.env.E2E_PASSWORD ?? '';

export default {
  tests: ['tests/**/*.e2e.ts'],
  targets: [{ name: 'chromium', engine: web({ browser: 'chromium' }), app: { url } }],
  credentials: {
    developer: { username: 'dev@a.test', password },
    dba: { username: 'dba@a.test', password },
  },
  video: 'retain-on-failure',
  output: '.e2e',
} satisfies E2EConfig;
