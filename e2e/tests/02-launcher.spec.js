// The launcher and the way between the portal and an app.
import { test, expect } from '@playwright/test';
import { writeFileSync, rmSync } from 'node:fs';
import { join } from 'node:path';
import { ALEX, logIn, userMenu, watchErrors } from '../helpers.js';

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

test('an app that is registered but not running says so', async ({ page }) => {
  const apps = join(process.env.BURROW_E2E_DIR, 'apps.d');
  writeFileSync(join(apps, 'sleepy.conf'), `NAME=sleepy\nTITLE=Sleepy\nDESCRIPTION="Never started"\nSOCKET=${join(process.env.BURROW_E2E_DIR, 'sleepy.sock')}\nUNIT=sleepy.service\nORDER=50\n`);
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
