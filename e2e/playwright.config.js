// Playwright config. serve.js resets a scratch database, builds the portal
// and a stand-in app (fakeapp/), and runs them the way they run on a server:
// the portal on a random port over HTTPS with a self-signed certificate made
// in the run's temporary directory, the app on a unix socket and registered
// through an apps directory, with a stand-in for the updater answering the
// portal's request files.
//
// Needs BURROW_E2E_DATABASE_URL: a PostgreSQL database whose name ends in
// _e2e, whose Core schema each run drops (cmd/devtool refuses any other
// name), e.g.
//
//   createdb burrow_e2e
//   BURROW_E2E_DATABASE_URL=postgres:///burrow_e2e?host=/var/run/postgresql npx playwright test
//
// The tests share the one installation and build on each other in file
// order (01-..., 02-...): the first makes the first user.
import { defineConfig } from '@playwright/test';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const DSN = process.env.BURROW_E2E_DATABASE_URL;
if (!DSN) throw new Error('Set BURROW_E2E_DATABASE_URL to a scratch database whose name ends in _e2e (its Core schema is dropped on every run).');

// This file is evaluated again in each worker process, so the chosen values
// are pinned into the environment on first evaluation and reused afterwards.
if (!process.env.BURROW_E2E_PORT) process.env.BURROW_E2E_PORT = String(20000 + Math.floor(Math.random() * 10000));
if (!process.env.BURROW_E2E_DIR) process.env.BURROW_E2E_DIR = mkdtempSync(join(tmpdir(), 'burrow-e2e-'));
process.env.BURROW_E2E_BASE = `https://127.0.0.1:${process.env.BURROW_E2E_PORT}`;

export default defineConfig({
  testDir: './tests',
  timeout: 30_000,
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  use: {
    baseURL: process.env.BURROW_E2E_BASE,
    ignoreHTTPSErrors: true, // the self-signed certificate
    viewport: { width: 1300, height: 850 },
    screenshot: 'only-on-failure',
  },
  webServer: {
    command: 'node serve.js',
    url: process.env.BURROW_E2E_BASE + '/api/version',
    ignoreHTTPSErrors: true,
    reuseExistingServer: false,
    timeout: 180_000,
    gracefulShutdown: { signal: 'SIGTERM', timeout: 5000 },
  },
  projects: [{ name: 'chromium', use: { browserName: 'chromium' } }],
});
