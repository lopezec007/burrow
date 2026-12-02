// The launcher and the way between the portal and an app.
import { test, expect } from '@playwright/test';
import { writeFileSync, rmSync } from 'node:fs';
import { join } from 'node:path';
import { ALEX, installation, logIn, userMenu, watchErrors } from '../helpers.js';

test.beforeEach(async ({ page }) => { await logIn(page); });

test('open an app from its tile, and come back through the Burrow menu', async ({ page }) => {
  const errors = watchErrors(page);
  await page.goto('/');
  await page.locator('.app-tile[data-app="fake"]').click();
  await expect(page).toHaveURL(/\/fake\/#\/home$/);
  // The app's title bar is the shared one: its name, its pages, its version, and who is here.
  await expect(page.locator('.topbar .brand')).toHaveText('Fake');
  await expect(page.locator('#nav a')).toHaveText(['Home', 'Other']);
  await expect(page.locator('#app-version')).toHaveText('v1.0.0');
  await expect(userMenu(page)).toHaveText(ALEX.name);
  await expect(page.locator('#hello')).toHaveText(`Hello, ${ALEX.name}`);

  // What the portal told the app, and what it kept from it.
  const who = JSON.parse(await page.locator('#whoami').textContent());
  const me = (await (await page.request.get('/api/session')).json()).user;
  expect(who).toMatchObject({ auth: 'session', user_id: me.id, token: '', path: '/api/whoami', prefix: '/fake', proto: 'https' });
  expect(who.cookies || []).not.toContain('__Host-burrow-session');

  // The Burrow menu: home and the apps, this one marked.
  await page.locator('#btn-burrow').click();
  const menu = page.locator('.popover .menu');
  await expect(menu.getByRole('menuitem')).toHaveText(['Burrow home', 'Fake']);
  await expect(menu.getByRole('menuitem', { name: 'Fake' })).toHaveAttribute('aria-current', 'true');
  await menu.getByRole('menuitem', { name: 'Burrow home' }).click();
  await expect(page.locator('#app-tiles')).toBeVisible();
  await expect(page).toHaveTitle('Apps · Burrow');

  // "Account…" in an app's user menu is the portal's page.
  await page.goto('/fake/');
  await userMenu(page).click();
  await page.getByRole('menuitem', { name: 'Account…' }).click();
  await expect(page).toHaveURL(/\/#\/account$/);
  await expect(page.locator('#account-name')).toHaveValue(ALEX.name);
  expect(errors).toEqual([]);
});

// The strip that keeps the gap under the title bar clear (main::before) is
// painted over whatever starts inside its reach: the first tile once lost
// the top of its border to it.
const coveredAtTop = (page) => page.evaluate(() => {
  const first = [...document.querySelector('.portal-page').children].find((c) => c.getClientRects().length);
  const r = first.getBoundingClientRect();
  const at = document.elementFromPoint(r.left + Math.min(r.width / 2, 30), r.top + 1);
  return at && at.closest('.portal-page') ? null : `${first.tagName}.${first.className} is under ${at ? at.tagName : 'nothing'} at its top edge (top ${r.top})`;
});

for (const [width, height] of [[1300, 850], [800, 600], [390, 800]]) {
  test(`nothing is painted over the top of a page's content (${width}x${height})`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    for (const [route, ready] of [['#/apps', '.app-tile'], ['#/account', '#account-name'], ['#/users', '.ref-table'], ['#/tokens', '#tokens-table'], ['#/updates', '#updates-table']]) {
      await page.goto(`/${route}`);
      await expect(page.locator(ready).first()).toBeVisible();
      // Polled: on a narrow window the title bar wraps, and the page moves
      // down a moment later, when the shell has measured it.
      await expect.poll(() => coveredAtTop(page), { message: route }).toBeNull();
    }
    // The first tile's whole frame: every corner of it is the tile itself.
    await page.goto('/#/apps');
    const tile = page.locator('.app-tile').first();
    await expect(tile).toBeVisible();
    await expect.poll(() => tile.evaluate((t) => {
      const r = t.getBoundingClientRect();
      return [[r.left + 12, r.top + 0.5], [r.right - 12, r.top + 0.5], [r.left + 0.5, r.top + 12], [r.left + 12, r.bottom - 0.5]]
        .map(([x, y]) => document.elementFromPoint(x, y)?.closest('.app-tile') === t);
    })).toEqual([true, true, true, true]);
  });
}

test('the keyboard focus ring of the first tile is whole', async ({ page }) => {
  await page.goto('/#/apps');
  const tile = page.locator('.app-tile').first();
  await expect(tile).toBeVisible();
  const box = await tile.boundingBox();
  // The ring is drawn in the 4px above the tile (and around it): that band, before and after.
  const band = () => page.screenshot({ clip: { x: box.x + 20, y: box.y - 4, width: box.width - 40, height: 4 } });
  await page.mouse.move(box.x + box.width / 2, box.y + box.height + 200);
  const plain = await band();
  for (let i = 0; i < 30 && !(await tile.evaluate((t) => t.matches(':focus-visible'))); i++) await page.keyboard.press('Tab');
  await expect(tile).toBeFocused();
  expect(await tile.evaluate((t) => t.matches(':focus-visible'))).toBe(true);
  expect(Buffer.compare(plain, await band()), 'the ring shows above the tile').not.toBe(0);
});

test('an app that is registered but not running says so', async ({ page }) => {
  const { dir } = installation();
  const apps = join(dir, 'apps.d');
  writeFileSync(join(apps, 'sleepy.conf'), `NAME=sleepy\nTITLE=Sleepy\nDESCRIPTION="Never started"\nSOCKET=${join(dir, 'sleepy.sock')}\nUNIT=sleepy.service\nORDER=50\n`);
  try {
    // The registry is read again by itself (within a second); no restart.
    const tile = page.locator('.app-tile[data-app="sleepy"]');
    await expect(async () => {
      await page.goto('/');
      await expect(tile).toBeVisible({ timeout: 1000 });
    }).toPass({ timeout: 10_000 });
    await expect(tile).toHaveClass(/down/);
    await expect(tile.locator('.down-chip')).toHaveText('not running');
    await tile.click();
    await expect(page.locator('h1')).toHaveText('Sleepy is not running');
    await expect(page.locator('code')).toHaveText('systemctl status sleepy.service');
    const api = await page.request.get('/sleepy/api/anything');
    expect(api.status()).toBe(502);
    expect(await api.json()).toEqual({ error: 'Sleepy is not running' });
    await page.getByRole('link', { name: 'Burrow home' }).click();
    await expect(page.locator('#app-tiles')).toBeVisible();
  } finally {
    rmSync(join(apps, 'sleepy.conf'), { force: true });
  }
  // Unregistered again: gone from the launcher, and its path is nobody's.
  await expect(async () => {
    const apps = (await (await page.request.get('/api/session')).json()).apps;
    expect(apps.map((a) => a.name)).toEqual(['fake']);
  }).toPass({ timeout: 10_000 });
});
