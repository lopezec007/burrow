// Playwright config. serve.js resets a scratch schema, builds the portal
// and a stand-in app (fakeapp/), and runs them the way they run on a server:
// the portal on a random port over HTTPS with a self-signed certificate made
// in the run's temporary directory, the app on a unix socket and registered
// through an apps directory, with a stand-in for the updater answering the
// portal's request files.
//
// Needs BURROW_E2E_DATABASE_URL: a PostgreSQL database whose name ends in
// _e2e, whose Core schemas each run drops (cmd/devtool refuses any other
// name), e.g.
//
//   createdb burrow_e2e
//   BURROW_E2E_DATABASE_URL=postgres:///burrow_e2e?host=/var/run/postgresql npx playwright test
//
// The whole suite runs in Chromium and in Firefox: they lay pages out and
// style form controls differently enough that each has shown a bug the
// other did not. The tests of a run share one installation and build on
// each other in file order (01-..., 02-...: the first makes the first user),
// so each browser has an installation of its own: its own portal, port,
// directory and schema ("core", "core_firefox") in the one database.
// `--project=firefox` runs one of them (and starts only its installation).
import { defineConfig } from '@playwright/test';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const DSN = process.env.BURROW_E2E_DATABASE_URL;
if (!DSN) throw new Error('Set BURROW_E2E_DATABASE_URL to a scratch database whose name ends in _e2e (its Core schemas are dropped on every run).');

// This file is evaluated again in each worker process, so the chosen values
// are pinned into the environment on first evaluation and reused afterwards.
if (!process.env.BURROW_E2E_PORT) process.env.BURROW_E2E_PORT = String(20000 + 2 * Math.floor(Math.random() * 5000));
const BROWSERS = ['chromium', 'firefox'];
const installs = BROWSERS.map((name, i) => {
  const key = `BURROW_E2E_DIR_${name.toUpperCase()}`;
  if (!process.env[key]) process.env[key] = mkdtempSync(join(tmpdir(), `burrow-e2e-${name}-`));
  const port = Number(process.env.BURROW_E2E_PORT) + i;
  return { name, port, dir: process.env[key], base: `https://127.0.0.1:${port}`, schema: i === 0 ? 'core' : `core_${name}` };
});
// Only the installations of the projects asked for (all of them, unless --project names some).
const asked = process.argv.flatMap((a, i, all) => (a === '--project' ? [all[i + 1]] : a.startsWith('--project=') ? [a.slice(10)] : []));
const wanted = installs.filter((x) => !asked.length || asked.includes(x.name));

export default defineConfig({
  testDir: './tests',
  timeout: 30_000,
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  use: {
    ignoreHTTPSErrors: true, // the self-signed certificate
    viewport: { width: 1300, height: 850 },
    screenshot: 'only-on-failure',
  },
  webServer: wanted.map((x) => ({
    command: 'node serve.js',
    env: { BURROW_E2E_PORT: String(x.port), BURROW_E2E_DIR: x.dir, BURROW_E2E_SCHEMA: x.schema },
    url: `${x.base}/api/version`,
    ignoreHTTPSErrors: true,
    reuseExistingServer: false,
    timeout: 180_000,
    gracefulShutdown: { signal: 'SIGTERM', timeout: 5000 },
  })),
  // metadata: where this project's installation is, for the tests that look
  // at its files or talk to it without a browser (helpers.js, installation()).
  projects: installs.map((x) => ({
    name: x.name,
    use: { browserName: x.name, baseURL: x.base },
    metadata: { dir: x.dir, base: x.base },
  })),
});
