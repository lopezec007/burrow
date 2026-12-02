// Updates: the portal asks, the (stand-in) updater does, the page follows.
import { test, expect } from '@playwright/test';
import { readdirSync } from 'node:fs';
import { join } from 'node:path';
import { ALEX, installation, logIn, watchErrors } from '../helpers.js';

test('check for updates, install one with the password, read the log', async ({ page }) => {
  const errors = watchErrors(page);
  await logIn(page);
  await page.goto('/#/updates');
  await expect(page).toHaveTitle('Updates · Burrow');
  const burrow = page.locator('#updates-table .row[data-name="burrow"]');
  const fake = page.locator('#updates-table .row[data-name="fake"]');
  await expect(burrow.locator('.running')).toHaveText('v0.2.0');
  await expect(fake.locator('.running')).toHaveText('v1.0.0');
  await expect(fake.locator('.state-chip')).toHaveText('Not checked yet');
  await expect(fake.locator('.install')).toHaveCount(0);

  // Checking: every component, and the page follows the updater by itself.
  await page.locator('#btn-check').click();
  await expect(fake.locator('.state-chip')).toHaveText('Update available', { timeout: 10_000 });
  await expect(fake.locator('.latest')).toHaveText('v1.1.0');
  await expect(burrow.locator('.state-chip')).toHaveText('Up to date');
  await expect(burrow.locator('.install')).toHaveCount(0);
  await expect(page.locator('#btn-check')).toBeEnabled();

  // Installing asks for the admin's own password, and a wrong one asks for nothing.
  await fake.locator('.install').click();
  await expect(page.locator('#install-dialog')).toContainText('Install Fake v1.1.0?');
  await page.locator('#install-password').fill('not it');
  await page.locator('#install-password').press('Enter');
  await expect(page.locator('#install-dialog .login-error')).toHaveText('Wrong password.');
  expect(readdirSync(join(installation().dir, 'update', 'requests'))).toEqual([]);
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
