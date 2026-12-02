// Logging in: the first user of a new installation, logging out and in,
// and being sent to log in on the way to a page of an app.
import { test, expect } from '@playwright/test';
import { ALEX, PORTAL_VERSION, logIn, userMenu, watchErrors } from '../helpers.js';

test.describe.configure({ mode: 'serial' });

// What ?next= must not follow: other sites, written plainly or so that they
// only turn into one when the browser resolves the path ("/.//host" and
// "/x/..//host" are "//host").
const BAD_NEXT = [
  'https://example.com/', '//example.com/', '/\\example.com',
  '/.//example.com/login', '/fake/..//example.com', '/%2e//example.com/', '/fake/%2e%2e//example.com/x', '/./\\example.com',
];

test('a new installation makes its first user, who is an admin', async ({ page }) => {
  const errors = watchErrors(page);
  await page.goto('/');
  await expect(page.locator('#login-title')).toHaveText('Welcome to Burrow');
  await expect(page).toHaveTitle('Log in · Burrow');
  // The title bar is the name alone.
  await expect(page.locator('.topbar .brand')).toHaveText('Burrow');
  await expect(page.locator('#nav')).toHaveCount(0);

  // A name, and a password typed twice; the meter only advises.
  await page.locator('#login-submit').click();
  await expect(page.locator('#login-error')).toHaveText('Type your name.');
  await page.locator('#login-name').fill(ALEX.name);
  await page.locator('#login-password').fill(ALEX.password);
  await expect(page.locator('.pw-meter .pw-label')).not.toHaveText('');
  await page.locator('#login-confirm').fill('something else');
  await page.locator('#login-submit').click();
  await expect(page.locator('#login-error')).toHaveText('The two passwords are not the same.');
  await page.locator('#login-confirm').fill(ALEX.password);
  await page.locator('#login-submit').click();

  // In: the launcher, with the admin's pages in the navigation.
  await expect(userMenu(page)).toHaveText(ALEX.name);
  await expect(page).toHaveTitle('Apps · Burrow');
  await expect(page.locator('#nav a')).toHaveText(['Apps', 'Users', 'API tokens', 'Updates']);
  await expect(page.locator('#app-version')).toHaveText(PORTAL_VERSION);
  const tile = page.locator('.app-tile[data-app="fake"]');
  await expect(tile.locator('.app-title')).toContainText('Fake');
  await expect(tile.locator('.version')).toHaveText('v1.0.0');
  await expect(tile.locator('.app-desc')).toHaveText('A stand-in app');
  expect(errors).toEqual([]);
});

test('logging out and in again, with a wrong password first', async ({ page }) => {
  await logIn(page);
  await page.goto('/');
  await userMenu(page).click();
  await page.getByRole('menuitem', { name: 'Log out' }).click();
  await expect(page.locator('#login-title')).toHaveText('Log in');
  // The session is over for the API too.
  expect((await page.request.get('/api/users')).status()).toBe(401);

  await expect(page.locator('#login-user')).toHaveValue(/\d+/);
  await page.locator('#login-password').fill('not it');
  await page.locator('#login-submit').click();
  await expect(page.locator('#login-error')).toHaveText('Wrong password.');
  await page.locator('#login-password').fill(ALEX.password);
  await page.locator('#login-password').press('Enter');
  await expect(userMenu(page)).toHaveText(ALEX.name);
});

test('a link into an app leads through the login page and on to where it pointed', async ({ page }) => {
  const errors = watchErrors(page);
  await page.goto('/fake/?from=mail#/other?x=42');
  // Nobody is logged in: the portal's login page, remembering where to go.
  await expect(page.locator('#login-title')).toHaveText('Log in');
  expect(new URL(page.url()).searchParams.get('next')).toBe('/fake/?from=mail');
  expect(new URL(page.url()).hash).toBe('#/other?x=42');
  await page.locator('#login-password').fill(ALEX.password);
  await page.locator('#login-submit').click();
  // ...and on to the very page, fragment and all.
  await expect(page.locator('#other')).toHaveText('Other page, x=42');
  expect(new URL(page.url()).pathname + new URL(page.url()).search).toBe('/fake/?from=mail');
  await expect(userMenu(page)).toHaveText(ALEX.name);
  expect(errors).toEqual([]);
});

test('next only leads to this site, and someone already logged in goes straight on', async ({ page }) => {
  await logIn(page);
  await page.goto('/?next=%2Ffake%2F#/other?x=7');
  await expect(page.locator('#other')).toHaveText('Other page, x=7');
  // Another site is not followed: the launcher instead. That goes for the
  // paths that only become another host once the browser has resolved them.
  const origin = new URL(page.url()).origin;
  for (const bad of BAD_NEXT) {
    await page.goto(`/?next=${encodeURIComponent(bad)}`);
    await expect(page.locator('#app-tiles'), bad).toBeVisible();
    expect(new URL(page.url()).origin, bad).toBe(origin);
    expect(new URL(page.url()).search, bad).toBe('');
  }
});

test('logging in with a next that names another site stays here', async ({ page }) => {
  for (const bad of BAD_NEXT) {
    await page.context().clearCookies();
    await page.goto(`/?next=${encodeURIComponent(bad)}`);
    await expect(page.locator('#login-title'), bad).toHaveText('Log in');
    const origin = new URL(page.url()).origin;
    await page.locator('#login-password').fill(ALEX.password);
    await page.locator('#login-submit').click();
    await expect(page.locator('#app-tiles'), bad).toBeVisible();
    expect(new URL(page.url()).origin, bad).toBe(origin);
  }
});

test('without a session an app answers nothing but the way to log in', async ({ request, page }) => {
  expect((await request.get('/fake/api/whoami')).status()).toBe(401);
  expect((await request.post('/fake/api/whoami', { data: {} })).status()).toBe(401);
  const res = await request.get('/fake/', { headers: { Accept: 'text/html' }, maxRedirects: 0 });
  expect(res.status()).toBe(303);
  expect(res.headers().location).toBe('/?next=%2Ffake%2F');
  // /fake is /fake/.
  const bare = await request.get('/fake', { maxRedirects: 0 });
  expect(bare.status()).toBe(308);
  expect(bare.headers().location).toBe('/fake/');

  // A session that ends while an app's page is open: its next call sends the browser to log in, and back.
  await logIn(page);
  await page.goto('/fake/');
  await expect(page.locator('#hello')).toHaveText(`Hello, ${ALEX.name}`);
  await page.context().clearCookies();
  await page.locator('#btn-call').click();
  await expect(page.locator('#login-title')).toHaveText('Log in');
  expect(new URL(page.url()).searchParams.get('next')).toBe('/fake/');
  await page.locator('#login-password').fill(ALEX.password);
  await page.locator('#login-submit').click();
  await expect(page.locator('#hello')).toHaveText(`Hello, ${ALEX.name}`);
});
