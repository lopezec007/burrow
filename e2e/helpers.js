// Shared by the tests: who is who in the run's installation, and logging in
// without going through the login page (which 01-auth.spec.js covers).
import { expect, test } from '@playwright/test';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';

/** The installation the running test's browser has to itself: {dir, base} (playwright.config.js). */
export const installation = () => test.info().project.metadata;

/** The version the portal under test is, as main.go has it ("v0.3.0"). */
export const PORTAL_VERSION = `v${/\bVersion\s*=\s*"([^"]+)"/.exec(readFileSync(join(import.meta.dirname, '..', 'main.go'), 'utf8'))[1]}`;
/** The portal's next release ("v0.4.1"), which the stand-in updater can install (serve.js). */
export const PORTAL_NEXT = PORTAL_VERSION.replace(/\d+$/, (n) => String(Number(n) + 1));

/** The first user, made by 01-auth.spec.js: an admin. */
export const ALEX = { name: 'Alex', password: 'alex-e2e-password' };
/** A second person, made by 03-users.spec.js. */
export const JORDAN = { name: 'Jordan', password: 'jordan-e2e-password' };

/** Log this page's browser context in as the user of that name. Navigate afterwards for the page to follow. */
export async function logIn(page, who = ALEX) {
  const session = await (await page.request.get('/api/session')).json();
  const user = session.users.find((u) => u.name === who.name);
  expect(user, `user ${who.name} exists`).toBeTruthy();
  const res = await page.request.post('/api/auth/login', { data: { user_id: user.id, password: who.password } });
  expect(res.ok(), `log in as ${who.name}: ${await res.text()}`).toBeTruthy();
  return user;
}

/** The title bar's user menu button. */
export const userMenu = (page) => page.locator('#user-menu');

/** Fail the test on any error the page logs or throws. Call first; returns the list (to allow expected ones). */
export function watchErrors(page) {
  const errors = [];
  page.on('pageerror', (e) => errors.push(String(e)));
  page.on('console', (m) => { if (m.type() === 'error') errors.push(m.text()); });
  return errors;
}
