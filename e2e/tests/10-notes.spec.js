// Release notes: what an update brings, in the Install confirmation, behind
// the row's "What's new", folded per component in Update all's, and behind
// "What changed" after the install. A release without a changelog entry is
// told by its commit's subject, and says so; one neither tells is left out;
// what the repository wrote is shown as text, whatever it looks like.
//
// After 08-update-all.spec.js: the portal runs its next release, Fake v1.5.0.
// With BURROW_E2E_SHOTS set (see 06-screens.spec.js) it leaves pictures, in
// notes-*.png.
import { test, expect } from '@playwright/test';
import { mkdirSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { ALEX, PORTAL_NEXT, installation, logIn, watchErrors } from '../helpers.js';

const flag = (name, text) => writeFileSync(join(installation().dir, name), text);
const unflag = (name) => rmSync(join(installation().dir, name), { force: true });
const shot = async (page, name) => {
  if (!process.env.BURROW_E2E_SHOTS) return;
  const dir = join(process.env.BURROW_E2E_SHOTS, test.info().project.name);
  mkdirSync(dir, { recursive: true });
  await page.screenshot({ path: join(dir, `notes-${name}.png`) });
};
// What the updater would have read: "r TAG SUBJECT" per release tag, "c LINE" per line of CHANGELOG.md.
const records = (tags, changelog) => [
  ...tags.map(([tag, subject]) => `r ${tag} ${subject}`),
  ...changelog.split('\n').map((line) => `c ${line}`),
].join('\n') + '\n';

const HOSTILE = '<img src=x onerror="window.__pwned = 1"> <script>window.__pwned = 2</script>';
const FAKE = records([
  ['v1.8.0', '1.8.0: not shown, the changelog has it'],
  ['v1.7.0', '1.7.0: lists sort by date; the export keeps accents'],
  ['v1.6.0', '1.6.0: not shown either'],
  ['v1.5.4', '1.5.4: four'], ['v1.5.3', '1.5.3: three'], ['v1.5.2', '1.5.2: two'], ['v1.5.1', '1.5.1: one'],
  ['v1.5.0', '1.5.0: what runs'],
], `# Changelog

## 1.8.0 (2026-12-02)

### Changed
- Pages fill the width.
- ${HOSTILE}
- [a link](javascript:alert(1)) and https://example.com/
- ${'A very long line that goes on and on. '.repeat(10)}

### Fixed
- The totals no longer count retired items.

## 1.6.0
### Changed
${Array.from({ length: 9 }, (_, i) => `- change ${i + 1}`).join('\n')}

## 1.5.0
- what runs, never shown
`);

test.describe.configure({ mode: 'serial' });

test('Install shows what the update brings, newest first and cut short; the fallback says so; hostile text stays text', async ({ page }) => {
  const errors = watchErrors(page);
  flag('fake.notes', FAKE);
  flag('fake.latest', 'v1.8.0');
  await logIn(page);
  await page.goto('/#/updates');
  const fake = page.locator('#updates-table .row[data-name="fake"]');
  await page.locator('#btn-check').click();
  await expect(fake.locator('.install')).toHaveText('Install v1.8.0', { timeout: 10_000 });
  await expect(fake.locator('button.notes')).toHaveText('What’s new');
  await expect(page.locator('#updates-table .row[data-name="burrow"] button.notes')).toHaveCount(0);

  await fake.locator('.install').click();
  const dialog = page.locator('#install-dialog');
  const notes = dialog.locator('.release-notes');
  await expect(notes).toBeVisible();
  await expect(dialog.locator('.notes-lead')).toHaveText('What’s new');
  // Five releases of the seven, newest first, then an honest count.
  await expect(notes.locator('.release h3')).toHaveText(['v1.8.0 2026-12-02', 'v1.7.0', 'v1.6.0', 'v1.5.4', 'v1.5.3']);
  await expect(notes.locator(':scope > .notes-more')).toHaveText('and 2 more releases');
  const v18 = notes.locator('.release[data-version="1.8.0"]');
  await expect(v18.locator('h4')).toHaveText(['Changed', 'Fixed']);
  await expect(v18.locator('li').nth(0)).toHaveText('Pages fill the width.');
  // Six changes of a release at most, each a line of 160 characters at most.
  await expect(v18.locator('li')).toHaveCount(5);
  await expect(v18.locator('li').nth(3)).toHaveText(/^A very long line that goes on and on\. .*…$/);
  expect((await v18.locator('li').nth(3).textContent()).length).toBe(160);
  const v16 = notes.locator('.release[data-version="1.6.0"]');
  await expect(v16.locator('li')).toHaveCount(6);
  await expect(v16.locator('.notes-more')).toHaveText('and 3 more changes');
  // No changelog entry: the release commit's subject, and the page says that is what it is.
  const v17 = notes.locator('.release[data-version="1.7.0"]');
  await expect(v17).toHaveAttribute('data-source', 'commit');
  await expect(v17.locator('.notes-source')).toHaveText('No changelog entry: this is the release commit’s summary.');
  await expect(v17.locator('li')).toHaveText(['lists sort by date', 'the export keeps accents']);
  await expect(v18.locator('.notes-source')).toHaveCount(0);
  // Text, never markup or links.
  await expect(v18.locator('li').nth(1)).toHaveText(HOSTILE);
  await expect(v18.locator('li').nth(2)).toHaveText('[a link](javascript:alert(1)) and https://example.com/');
  await expect(dialog.locator('img, script, a')).toHaveCount(0);
  expect(await page.evaluate(() => window.__pwned)).toBeUndefined();
  await shot(page, 'install');
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(dialog).toHaveCount(0);

  // The same from the row, without starting an install.
  await fake.locator('button.notes').click();
  const view = page.locator('#notes-dialog');
  await expect(view.locator('.modal-head')).toContainText('Fake: what’s new');
  await expect(view.locator('#notes-pending .notes-lead')).toHaveText('What v1.8.0 brings, over v1.5.0');
  await expect(view.locator('#notes-pending .release h3').first()).toHaveText('v1.8.0 2026-12-02');
  await view.locator('.modal-foot .primary').click();
  await expect(view).toHaveCount(0);

  // Installed: the row offers what that update brought, until the next one.
  await fake.locator('.install').click();
  await page.locator('#install-password').fill(ALEX.password);
  await page.locator('#install-password').press('Enter');
  await expect(fake.locator('.running')).toHaveText('v1.8.0', { timeout: 20_000 });
  await expect(fake.locator('.install')).toHaveCount(0);
  await expect(fake.locator('button.notes')).toHaveText('What changed');
  await expect(fake.locator('button.notes')).toHaveAttribute('title', 'What the last update (v1.5.0 → v1.8.0) brought');
  await shot(page, 'row-what-changed');
  await fake.locator('button.notes').click();
  await expect(view.locator('.modal-head')).toContainText('Fake: what changed');
  await expect(view.locator('#notes-pending')).toHaveCount(0);
  await expect(view.locator('#notes-last .notes-lead')).toHaveText('The last update, v1.5.0 → v1.8.0');
  await expect(view.locator('#notes-last .release h3')).toHaveText(['v1.8.0 2026-12-02', 'v1.7.0', 'v1.6.0', 'v1.5.4', 'v1.5.3']);
  await expect(view.locator('img, script, a')).toHaveCount(0);
  await shot(page, 'what-changed');
  await view.locator('.modal-foot .primary').click();
  expect(await page.evaluate(() => window.__pwned)).toBeUndefined();
  expect(errors).toEqual([]);
});

test('Update all folds each component’s notes under it; without any, nothing is said', async ({ page }) => {
  const errors = watchErrors(page);
  // A release of each: the portal's told by its changelog, the app's by its commit alone.
  const after = PORTAL_NEXT.replace(/\d+$/, (n) => String(Number(n) + 1));
  flag('burrow.latest', after);
  flag('burrow.notes', records([[after, `${after.slice(1)}: not shown`]],
    `## ${after.slice(1)} (2026-12-02)\n### Changed\n- Release notes on the Updates page.\n### Fixed\n- A fix.\n`));
  flag('fake.latest', 'v1.9.0');
  flag('fake.notes', records([['v1.9.0', '1.9.0: a calendar view; fewer clicks to add'], ['v1.8.0', '1.8.0: what runs']], '# Changelog\n'));
  await logIn(page);
  await page.goto('/#/updates');
  await page.locator('#btn-check').click();
  const all = page.locator('#btn-update-all');
  await expect(all).toHaveText('Update all (2)', { timeout: 10_000 });
  await all.click();
  const dialog = page.locator('#update-all-dialog');
  const items = dialog.locator('#update-all-list > li');
  await expect(items).toHaveCount(2);
  // Folded: the list stays a list of from -> to.
  const folds = dialog.locator('.notes-fold');
  await expect(folds).toHaveCount(2);
  await expect(folds.locator('summary')).toHaveText(['What’s new (1 release)', 'What’s new (1 release)']);
  await expect(folds.locator('.release-notes').first()).toBeHidden();
  await shot(page, 'update-all-folded');
  await folds.nth(0).locator('summary').click();
  await folds.nth(1).locator('summary').click();
  await expect(items.nth(0).locator('.release h3')).toHaveText(`${after} 2026-12-02`);
  await expect(items.nth(0).locator('li')).toHaveText(['Release notes on the Updates page.', 'A fix.']);
  await expect(items.nth(1).locator('.notes-source')).toHaveText('No changelog entry: this is the release commit’s summary.');
  await expect(items.nth(1).locator('.release li')).toHaveText(['a calendar view', 'fewer clicks to add']);
  await shot(page, 'update-all-open');
  await dialog.getByRole('button', { name: 'Cancel' }).click();

  // Neither a changelog entry nor a subject that says anything: no notes, and no noise.
  flag('fake.notes', records([['v1.9.0', 'v1.9.0']], ''));
  unflag('burrow.notes');
  await page.locator('#btn-check').click();
  const fake = page.locator('#updates-table .row[data-name="fake"]');
  await expect(fake.locator('button.notes')).toHaveText('What changed', { timeout: 10_000 }); // the last update's, still
  await all.click();
  await expect(dialog.locator('#update-all-list > li')).toHaveCount(2);
  await expect(dialog.locator('.notes-fold, .release-notes')).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await fake.locator('.install').click();
  await expect(page.locator('#install-dialog')).toBeVisible();
  await expect(page.locator('#install-dialog .release-notes')).toHaveCount(0);
  await page.locator('#install-dialog').getByRole('button', { name: 'Cancel' }).click();

  // As it was: nothing newer than what runs.
  flag('burrow.latest', PORTAL_NEXT);
  flag('fake.latest', 'v1.8.0');
  unflag('fake.notes');
  await page.locator('#btn-check').click();
  await expect(all).toHaveText('Nothing to update', { timeout: 10_000 });
  expect(errors).toEqual([]);
});
