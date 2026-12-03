// Update all: one confirmation, every component with a newer release, the
// portal first (which restarts the portal under the page), one install
// failing without stopping the other, and checking first on old news.
//
// Last in file order: the portal runs its next release afterwards. With
// BURROW_E2E_SHOTS set (see 06-screens.spec.js) it also leaves pictures of
// the dialog and of the run, in update-all-*.png.
import { test, expect } from '@playwright/test';
import { mkdirSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { ALEX, PORTAL_NEXT, PORTAL_VERSION, installation, logIn, watchErrors } from '../helpers.js';

const requests = () => readdirSync(join(installation().dir, 'update', 'requests'));
const flag = (name, text) => writeFileSync(join(installation().dir, name), text);
const unflag = (name) => rmSync(join(installation().dir, name), { force: true });
const shot = async (page, name) => {
  if (!process.env.BURROW_E2E_SHOTS) return;
  const dir = join(process.env.BURROW_E2E_SHOTS, test.info().project.name);
  mkdirSync(dir, { recursive: true });
  await page.screenshot({ path: join(dir, `update-all-${name}.png`) });
};
// The portal goes away while it restarts: the browser logs the requests that failed meanwhile.
const unexpected = (errors) => errors.filter((e) => !/Failed to load resource|NetworkError|net::ERR_|ERR_CONNECTION|401/.test(e));

test.describe.configure({ mode: 'serial' });

test('Update all is not offered when nothing is newer, and the API refuses it', async ({ page }) => {
  const errors = watchErrors(page);
  await logIn(page);
  await page.goto('/#/updates');
  const all = page.locator('#btn-update-all');
  await expect(page.locator('#updates-table .row[data-name="fake"] .state-chip')).toHaveText('Up to date');
  await expect(page.locator('#updates-table .row[data-name="burrow"] .state-chip')).toHaveText('Up to date');
  await expect(all).toBeDisabled();
  await expect(all).toHaveText('Nothing to update');
  await expect(all).toHaveAttribute('title', /^Nothing to update: every component runs the latest release known/);
  await shot(page, 'nothing-to-update');
  const refused = await page.request.post('/api/updates/install-all', { data: { password: ALEX.password } });
  expect(refused.status()).toBe(409);
  expect((await refused.json()).error).toMatch(/^there is nothing to install/);
  expect(requests()).toEqual([]);
  expect(errors).toEqual([]);
});

test('Update all: the portal first, through its restart, and one failure does not stop the other', async ({ page }) => {
  const errors = watchErrors(page);
  await logIn(page);
  // New releases of both; the app's will not start (the stand-in updater fails it).
  flag('burrow.latest', PORTAL_NEXT);
  flag('fake.latest', 'v1.4.0');
  flag('fake.fail', '');
  await page.goto('/#/updates');
  const burrow = page.locator('#updates-table .row[data-name="burrow"]');
  const fake = page.locator('#updates-table .row[data-name="fake"]');
  await page.locator('#btn-check').click();
  await expect(burrow.locator('.state-chip')).toHaveText('Update available', { timeout: 10_000 });
  await expect(fake.locator('.state-chip')).toHaveText('Update available');
  const all = page.locator('#btn-update-all');
  await expect(all).toBeEnabled();
  await expect(all).toHaveText('Update all (2)');

  // One confirmation, naming each component, from what it runs to what it gets, the portal first.
  await all.click();
  const dialog = page.locator('#update-all-dialog');
  await expect(dialog).toContainText('Update 2 components?');
  await expect(dialog.locator('#update-all-list li')).toHaveText([`Burrow ${PORTAL_VERSION} → ${PORTAL_NEXT}`, 'Fake v1.3.0 → v1.4.0']);
  await expect(dialog).toContainText('One after the other, Burrow first');
  await expect(dialog).toContainText('One failing does not stop the others');
  await expect(dialog.locator('.notes-fold')).toHaveCount(0); // no release notes known: nothing said about them
  await expect(dialog.locator('.modal-foot .primary')).toHaveText('Install 2 updates');
  await shot(page, 'confirm');
  await page.locator('#update-all-password').fill('not it');
  await page.locator('#update-all-password').press('Enter');
  await expect(dialog.locator('.login-error')).toHaveText('Wrong password.');
  expect(requests()).toEqual([]);
  await page.locator('#update-all-password').fill(ALEX.password);
  await page.locator('#update-all-password').press('Enter');
  await expect(dialog).toHaveCount(0);

  // The portal is installed first; the app waits its turn meanwhile.
  await expect(burrow).toHaveAttribute('data-state', 'installing', { timeout: 10_000 });
  await expect(fake).toHaveAttribute('data-state', 'queued');
  await expect(fake.locator('.state-chip')).toHaveText('Waiting for the updater');
  await expect(page.locator('#update-all-status')).toHaveText('Update all: 0 of 2 done; installing Burrow now, the rest wait their turn.');
  await expect(all).toBeDisabled();
  await expect(all).toHaveText('Update all');
  await shot(page, 'mid-run');
  // It restarts: the page says so, and keeps trying.
  await expect(page.locator('#updates-notice')).toBeVisible({ timeout: 10_000 });
  await expect(page.locator('#updates-notice')).toContainText('Burrow is not answering');
  await shot(page, 'mid-run-portal-restarting');

  // Back, as its next release; then the app, which fails and keeps what it ran.
  await expect(burrow.locator('.running')).toHaveText(PORTAL_NEXT, { timeout: 20_000 });
  await expect(page.locator('#updates-notice')).toBeHidden();
  await expect(fake.locator('.state-chip')).toHaveText('Failed', { timeout: 20_000 });
  await expect(fake.locator('.message')).toHaveText('deploy/install.sh of fake v1.4.0 failed (the log has its output); what was running before is still installed, or was put back');
  await expect(fake.locator('.running')).toHaveText('v1.3.0');
  await expect(fake.locator('.install')).toHaveText('Install v1.4.0');
  await expect(burrow.locator('.state-chip')).toHaveText('Up to date');
  await expect(burrow.locator('.install')).toHaveCount(0);
  await expect(page.locator('#update-all-status')).toHaveText(`Update all finished: Burrow runs ${PORTAL_NEXT}; Fake failed. Its row says why; it runs what ran before.`);
  await expect(page.locator('#toast')).toContainText(`Burrow is now ${PORTAL_NEXT}. Reload the page to use it.`);
  await expect(all).toHaveText('Update all (1)');
  await shot(page, 'finished');
  expect(requests()).toEqual([]);

  // The account of it outlives a reload of the page (the portal's offer), once.
  await page.reload();
  await expect(page.locator('#update-all-status')).toBeHidden();
  expect(unexpected(errors)).toEqual([]);
});

test('Update all on old news checks first, and confirms what that found', async ({ page }) => {
  const errors = watchErrors(page);
  unflag('fake.fail');
  await logIn(page);
  await page.clock.install();
  await page.goto('/#/updates');
  const fake = page.locator('#updates-table .row[data-name="fake"]');
  await expect(fake.locator('.install')).toHaveText('Install v1.4.0');
  // A while later, a newer release has been tagged that the page has not heard of.
  flag('fake.latest', 'v1.5.0');
  await page.clock.fastForward('11:00');
  await page.locator('#btn-update-all').click();
  const dialog = page.locator('#update-all-dialog');
  await expect(dialog.locator('#update-all-list li')).toHaveText(['Fake v1.3.0 → v1.5.0'], { timeout: 10_000 });
  await expect(dialog).toContainText('Update Fake?');
  await page.locator('#update-all-password').fill(ALEX.password);
  await dialog.locator('.modal-foot .primary').click();
  await expect(fake.locator('.running')).toHaveText('v1.5.0', { timeout: 20_000 });
  await expect(page.locator('#update-all-status')).toHaveText('Update all finished: Fake runs v1.5.0.');
  await expect(page.locator('#btn-update-all')).toBeDisabled();
  await expect(page.locator('#btn-update-all')).toHaveText('Nothing to update');
  await shot(page, 'finished-all-up-to-date');
  expect(errors).toEqual([]);
});
