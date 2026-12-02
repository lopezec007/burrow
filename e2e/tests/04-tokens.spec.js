// API tokens: made by an admin, shown once, good on an app's token paths
// until revoked.
import { test, expect, request as playwrightRequest } from '@playwright/test';
import { installation, logIn, watchErrors } from '../helpers.js';

test('make a token, use it against the app, revoke it', async ({ page }) => {
  const errors = watchErrors(page);
  await logIn(page);
  await page.goto('/#/tokens');
  await expect(page).toHaveTitle('API tokens · Burrow');
  await expect(page.locator('#tokens-table .empty')).toHaveText('No tokens yet.');

  await page.locator('#btn-new-token').click();
  // Only the apps that take tokens are offered.
  await expect(page.locator('#token-app option')).toHaveText(['Fake']);
  await page.locator('.modal-foot .primary').click();
  await expect(page.locator('.modal .login-error')).toContainText('Give the token a name');
  await page.locator('#token-name').fill('magpie');
  await page.locator('#token-name').press('Enter');

  // Shown this once.
  await expect(page.locator('.modal')).toContainText('shown this once');
  const token = await page.locator('#new-token').inputValue();
  expect(token).toMatch(/^[A-Za-z0-9_-]{43}$/);
  await expect(page.locator('.token-use')).toContainText(`Authorization: Bearer ${token}`);
  await page.locator('.modal-foot .primary').click();
  const row = page.locator('#tokens-table .row[data-name="magpie"]');
  await expect(row).toContainText('Fake');
  await expect(row).toContainText('never');
  await expect(page.locator('#main')).not.toContainText(token);

  // A program with the token and nothing else: no cookie, no browser.
  const program = await playwrightRequest.newContext({ baseURL: installation().base, ignoreHTTPSErrors: true });
  const auth = { Authorization: `Bearer ${token}` };
  const ok = await program.get('/fake/api/v1/ping', { headers: auth });
  expect(ok.status()).toBe(200);
  // The app is told which token, and never sees it.
  expect(await ok.json()).toMatchObject({ auth: 'token', token: 'magpie', user_id: 0, authorization: '', path: '/api/v1/ping' });
  // Only on the app's token paths, and only with the right token.
  expect((await program.get('/fake/api/whoami', { headers: auth })).status()).toBe(401);
  expect((await program.get('/api/users', { headers: auth })).status()).toBe(401);
  const wrong = await program.get('/fake/api/v1/ping', { headers: { Authorization: 'Bearer nonsense' } });
  expect(wrong.status()).toBe(401);
  expect(wrong.headers()['www-authenticate']).toContain('Bearer');
  expect((await program.get('/fake/api/v1/ping')).status()).toBe(401);

  // The use shows.
  await page.reload();
  await expect(row).not.toContainText('never');

  // A second token of the same name for the same app is refused.
  await page.locator('#btn-new-token').click();
  await page.locator('#token-name').fill('magpie');
  await page.locator('.modal-foot .primary').click();
  await expect(page.locator('.modal .login-error')).toContainText('already exists');
  await page.locator('.modal-foot button', { hasText: 'Cancel' }).click();

  // Revoked: it stops working at once.
  await row.locator('.delete').click();
  await page.locator('.modal-foot button', { hasText: 'Revoke' }).click();
  await expect(row).toHaveCount(0);
  expect((await program.get('/fake/api/v1/ping', { headers: auth })).status()).toBe(401);
  await program.dispose();
  // The one expected error: the browser logs the 409 of the duplicate name.
  expect(errors.filter((e) => !/409/.test(e))).toEqual([]);
});
