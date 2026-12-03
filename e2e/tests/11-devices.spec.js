// Phones: the Burrow app signs in with the password and gets a token of
// its own; with it the phone mints a token per app, which is the user at
// that app; the Account page lists the phones and signs them out.
import { test, expect, request as playwrightRequest } from '@playwright/test';
import { ALEX, installation, logIn, watchErrors } from '../helpers.js';

test('a phone signs in, an app on it gets in as the user, the Account page signs it out', async ({ page }) => {
  const errors = watchErrors(page);
  const alex = await logIn(page);
  await page.goto('/#/account');
  await expect(page.locator('#devices h2')).toHaveText('Phones');
  await expect(page.locator('#device-list .empty')).toHaveText('You are not signed in on any phone.');

  // The phone: no cookie, no browser. A wrong password is a wrong password.
  const phone = await playwrightRequest.newContext({ baseURL: installation().base, ignoreHTTPSErrors: true });
  expect((await phone.post('/api/auth/device', { data: { user_id: alex.id, password: 'guess', name: 'Pixel 9' } })).status()).toBe(401);
  const res = await phone.post('/api/auth/device', { data: { user_id: alex.id, password: ALEX.password, name: 'Pixel 9' } });
  expect(res.status()).toBe(201);
  expect(res.headers()['set-cookie']).toBeUndefined();
  const signedIn = await res.json();
  expect(signedIn.token).toMatch(/^bd_[A-Za-z0-9_-]{43}$/);
  expect(signedIn).toMatchObject({ device: { name: 'Pixel 9', apps: [] }, user: { id: alex.id, name: ALEX.name, is_admin: true } });
  const device = { Authorization: `Bearer ${signedIn.token}` };

  // What the phone learns: who it is, and what is installed.
  const me = await (await phone.get('/api/device', { headers: device })).json();
  expect(me.user.name).toBe(ALEX.name);
  expect(me.apps.map((a) => a.name)).toContain('fake');
  expect(me.burrow.version).toBeTruthy();
  // The device's token opens nothing else: not the admin's API, not an app.
  expect((await phone.get('/api/users', { headers: device })).status()).toBe(401);
  expect((await phone.get('/fake/api/whoami', { headers: device })).status()).toBe(401);

  // A token for the app: the user at that app, as a browser's session is.
  const minted = await (await phone.post('/api/device/tokens', { headers: device, data: { app: 'fake' } })).json();
  expect(minted.app).toBe('fake');
  expect(minted.token).toMatch(/^ba_[A-Za-z0-9_-]{43}$/);
  const app = { Authorization: `Bearer ${minted.token}` };
  const who = await phone.get('/fake/api/whoami', { headers: app });
  expect(who.status()).toBe(200);
  expect(await who.json()).toMatchObject({ auth: 'session', user_id: alex.id, token: '', authorization: '', path: '/api/whoami', prefix: '/fake' });
  expect(await (await phone.get('/fake/api/me', { headers: app })).json()).toMatchObject({ user: { id: alex.id, name: ALEX.name } });
  expect((await phone.post('/api/device/tokens', { headers: device, data: { app: 'nosuch' } })).status()).toBe(404);

  // The Account page shows the phone and what uses it.
  await page.reload();
  const row = page.locator('#device-list .device[data-name="Pixel 9"]');
  await expect(row.locator('.device-name')).toHaveText('Pixel 9');
  await expect(row.locator('.device-when')).toContainText('last used just now');
  await expect(row.locator('.device-apps .chip')).toHaveText(['Fake']);

  // Signing it out there: asked first, then the phone and its app are out at once.
  await row.locator('.device-sign-out').click();
  await expect(page.locator('.modal')).toContainText('Sign out “Pixel 9”?');
  await expect(page.locator('.modal')).toContainText('Fake');
  await page.locator('.modal-foot button', { hasText: 'Cancel' }).click();
  await expect(row).toHaveCount(1);
  expect((await phone.get('/fake/api/whoami', { headers: app })).status()).toBe(200);
  await row.locator('.device-sign-out').click();
  await page.locator('.modal-foot button', { hasText: 'Sign out' }).click();
  await expect(row).toHaveCount(0);
  await expect(page.locator('#device-list .empty')).toBeVisible();
  const gone = await phone.get('/fake/api/whoami', { headers: app });
  expect(gone.status()).toBe(401);
  expect(await gone.json()).toEqual({ error: 'not signed in' });
  expect((await phone.get('/api/device', { headers: device })).status()).toBe(401);

  // Signing out on the phone itself: the page no longer lists it.
  const again = await (await phone.post('/api/auth/device', { data: { user_id: alex.id, password: ALEX.password, name: 'Pixel 9' } })).json();
  await page.reload();
  await expect(row).toHaveCount(1);
  await expect(row.locator('.device-apps')).toHaveText('No app uses it yet');
  expect((await phone.delete('/api/device', { headers: { Authorization: `Bearer ${again.token}` } })).status()).toBe(204);
  await page.reload();
  await expect(page.locator('#device-list .empty')).toBeVisible();
  await phone.dispose();
  expect(errors).toEqual([]);
});
