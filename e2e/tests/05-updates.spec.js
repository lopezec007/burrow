// Updates: the portal asks, the (stand-in) updater does, the page follows.
import { test, expect } from '@playwright/test';
import { readdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { ALEX, PORTAL_VERSION, installation, logIn, watchErrors } from '../helpers.js';

const requests = () => readdirSync(join(installation().dir, 'update', 'requests'));

test('check for updates, install one with the password, read the log', async ({ page }) => {
  const errors = watchErrors(page);
  await logIn(page);
  await page.goto('/#/updates');
  await expect(page).toHaveTitle('Updates · Burrow');
  const burrow = page.locator('#updates-table .row[data-name="burrow"]');
  const fake = page.locator('#updates-table .row[data-name="fake"]');
  await expect(burrow.locator('.running')).toHaveText(PORTAL_VERSION);
  await expect(fake.locator('.running')).toHaveText('v1.0.0');

  // Nothing was ever checked: the page asks for a check by itself, and follows the updater.
  await expect(fake.locator('.state-chip')).toHaveText('Update available', { timeout: 10_000 });
  await expect(fake.locator('.latest')).toHaveText('v1.1.0');
  await expect(burrow.locator('.state-chip')).toHaveText('Up to date');
  await expect(burrow.locator('.install')).toHaveCount(0);
  await expect(page.locator('#btn-check')).toBeEnabled();
  // "Check now" asks again, for every component.
  const asked = Date.now();
  await page.locator('#btn-check').click();
  await expect(page.locator('#btn-check')).toBeEnabled({ timeout: 10_000 });
  // The updater's answer is awaited, not read once: the button is still enabled for a moment after the click,
  // and a file read in that moment is the last check's (seen once in Firefox on a busy machine).
  await expect.poll(() => Date.parse(JSON.parse(readFileSync(join(installation().dir, 'update', 'status', 'fake.json'), 'utf8')).checked_utc),
    { message: 'the updater checked again after the click', timeout: 15_000 }).toBeGreaterThan(asked - 2000);

  // The button says what it installs, and installing asks for the admin's own password.
  await expect(fake.locator('.install')).toHaveText('Install v1.1.0');
  await fake.locator('.install').click();
  await expect(page.locator('#install-dialog')).toContainText('Install Fake v1.1.0?');
  await expect(page.locator('#install-dialog')).toContainText('Fake runs v1.0.0.');
  await page.locator('#install-password').fill('not it');
  await page.locator('#install-password').press('Enter');
  await expect(page.locator('#install-dialog .login-error')).toHaveText('Wrong password.');
  expect(requests()).toEqual([]);
  await page.locator('#install-password').fill(ALEX.password);
  await page.locator('#install-password').press('Enter');
  await expect(page.locator('#install-dialog')).toHaveCount(0);
  await expect(fake.locator('.state-chip')).toHaveText(/Waiting for the updater|Installing v1\.1\.0/);

  // Done: the app answers with the new version.
  await expect(fake.locator('.running')).toHaveText('v1.1.0', { timeout: 20_000 });
  await expect(fake.locator('.state-chip')).toHaveText('Up to date');
  await expect(fake.locator('.install')).toHaveCount(0);

  // What the run printed.
  await fake.locator('.log').click();
  await expect(page.locator('#update-log')).toContainText('installed v1.1.0');
  await page.locator('.modal-foot button', { hasText: 'Close' }).click();

  // The launcher shows it too.
  await page.goto('/');
  await expect(page.locator('.app-tile[data-app="fake"] .version')).toHaveText('v1.1.0');
  // The one expected error: the browser logs the 401 of the wrong password.
  expect(errors.filter((e) => !/401/.test(e))).toEqual([]);
});

// `git pull && sudo deploy/install.sh` on the server, not through the page:
// the app runs a release the last check never saw.
test('after an install by hand, nothing older is offered, and the page catches up', async ({ page }) => {
  const errors = watchErrors(page);
  const { dir } = installation();
  const statusFile = join(dir, 'update', 'status', 'fake.json');
  await logIn(page);
  writeFileSync(join(dir, 'fake.latest'), 'v1.2.0');
  writeFileSync(join(dir, 'fake.version'), '1.2.0');

  // The last check (the test before) was moments ago: the page believes it,
  // and says what it sees. No button: there is nothing newer to install.
  await page.goto('/#/updates');
  const fake = page.locator('#updates-table .row[data-name="fake"]');
  await expect(fake.locator('.running')).toHaveText('v1.2.0');
  await expect(fake.locator('.latest')).toHaveText('v1.1.0');
  await expect(fake.locator('.state-chip')).toHaveText('Newer than latest');
  await expect(fake.locator('.message')).toHaveText('v1.2.0 is newer than the latest known release (v1.1.0): check for updates.');
  await expect(fake.locator('.install')).toHaveCount(0);
  expect(requests()).toEqual([]);
  // Nor will the portal do it when asked anyway.
  const refused = await page.request.post('/api/updates/fake/install', { data: { password: ALEX.password } });
  expect(refused.status()).toBe(409);
  expect((await refused.json()).error).toBe('Fake runs v1.2.0 and the latest release known is v1.1.0: there is nothing newer to install (check for updates to look again)');
  expect(requests()).toEqual([]);

  // A check older than a minute is made again when the page opens.
  const old = JSON.parse(readFileSync(statusFile, 'utf8'));
  writeFileSync(statusFile, JSON.stringify({ ...old, checked_utc: new Date(Date.now() - 5 * 60_000).toISOString().replace(/\.\d+Z$/, 'Z') }));
  await page.reload();
  await expect(fake.locator('.latest')).toHaveText('v1.2.0', { timeout: 10_000 });
  await expect(fake.locator('.state-chip')).toHaveText('Up to date');
  await expect(fake.locator('.install')).toHaveCount(0);

  // The installers leave the updater a request of their own (installed-<name>,
  // see install-lib.sh), so the status is fresh before anyone looks.
  writeFileSync(join(dir, 'fake.latest'), 'v1.3.0');
  writeFileSync(join(dir, 'fake.version'), '1.3.0');
  writeFileSync(join(dir, 'update', 'requests', 'installed-fake'), '');
  await expect.poll(() => JSON.parse(readFileSync(statusFile, 'utf8')), { timeout: 10_000 })
    .toMatchObject({ state: 'idle', installed: 'v1.3.0', latest: 'v1.3.0', message: 'deploy/install.sh installed v1.3.0' });
  const checks = JSON.parse(readFileSync(statusFile, 'utf8')).checked_utc;
  await page.reload();
  await expect(fake.locator('.running')).toHaveText('v1.3.0');
  await expect(fake.locator('.latest')).toHaveText('v1.3.0');
  await expect(fake.locator('.state-chip')).toHaveText('Up to date');
  await expect(fake.locator('.install')).toHaveCount(0);
  // Fresh, so the page did not ask again.
  await page.waitForTimeout(1500);
  expect(requests()).toEqual([]);
  expect(JSON.parse(readFileSync(statusFile, 'utf8')).checked_utc).toBe(checks);
  expect(errors).toEqual([]);
});
