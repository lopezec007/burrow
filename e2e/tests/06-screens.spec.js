// Not a test: pictures of every page, light and dark, for looking at.
// Runs only when BURROW_E2E_SHOTS names a directory to put them in:
//
//   BURROW_E2E_SHOTS=/tmp/burrow-shots npx playwright test
//
// Each browser's go into a directory of its own (chromium/, firefox/).
import { test, expect } from '@playwright/test';
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { logIn } from '../helpers.js';

const DIR = process.env.BURROW_E2E_SHOTS;

for (const scheme of ['light', 'dark']) {
  test(`screenshots (${scheme})`, async ({ browser }) => {
    test.skip(!DIR, 'set BURROW_E2E_SHOTS to take them');
    const dir = join(DIR, test.info().project.name);
    mkdirSync(dir, { recursive: true });
    const ctx = await browser.newContext({ ignoreHTTPSErrors: true, colorScheme: scheme, viewport: { width: 1300, height: 760 } });
    const page = await ctx.newPage();
    const shot = (name) => page.screenshot({ path: join(dir, `${name}-${scheme}.png`) });

    await page.goto('/');
    await expect(page.locator('#login-title')).toBeVisible();
    await shot('login');
    await logIn(page);
    await page.goto('/');
    await expect(page.locator('.app-tile').first()).toBeVisible();
    await shot('apps');
    await page.goto('/#/users');
    await expect(page.locator('.ref-table .row').nth(1)).toBeVisible();
    await page.locator('#btn-new-user').click();
    await shot('users');
    await page.goto('/#/tokens');
    await expect(page.locator('#tokens-table')).toBeVisible();
    await shot('tokens');
    await page.goto('/#/updates');
    await expect(page.locator('#updates-table .row').nth(1)).toBeVisible();
    await shot('updates');
    await page.goto('/#/account');
    await expect(page.locator('#account-name')).toBeVisible();
    await shot('account');
    await page.goto('/fake/');
    await expect(page.locator('#hello')).toBeVisible();
    await page.locator('#btn-burrow').click();
    await shot('app');
    await ctx.close();
  });
}
