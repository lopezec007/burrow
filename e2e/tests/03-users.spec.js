// Users and the admin's rules, and a person's own account.
import { test, expect } from '@playwright/test';
import { ALEX, JORDAN, logIn, userMenu, watchErrors } from '../helpers.js';

test.describe.configure({ mode: 'serial' });

const row = (page, name) => page.locator(`#main .ref-table .row[data-name="${name}"]`);

test('an admin adds a person, who chooses a password the first time they log in', async ({ page, browser }) => {
  const errors = watchErrors(page);
  await logIn(page);
  await page.goto('/#/users');
  await expect(page).toHaveTitle('Users · Burrow');
  await expect(row(page, ALEX.name)).toBeVisible();

  await page.locator('#btn-new-user').click();
  const draft = page.locator('.ref-table .row.new');
  await draft.locator('[data-col="name"] input').fill(JORDAN.name);
  await draft.locator('[data-col="name"] input').press('Enter');
  await expect(row(page, JORDAN.name)).toBeVisible();
  await expect(row(page, JORDAN.name).locator('[data-col="has_password"]')).toHaveText('not chosen yet');
  // Enter keeps adding only where a table says so: no second draft here.
  await expect(page.locator('.ref-table .row.new')).toHaveCount(0);

  // Jordan, in a browser of their own.
  const ctx = await browser.newContext({ ignoreHTTPSErrors: true });
  const theirs = await ctx.newPage();
  await theirs.goto('/');
  await theirs.locator('#login-user').selectOption({ label: JORDAN.name });
  await expect(theirs.locator('#login-submit')).toHaveText('Set password and log in');
  await expect(theirs.locator('.login-note')).toContainText('has no password yet');
  await theirs.locator('#login-password').fill(JORDAN.password);
  await theirs.locator('#login-confirm').fill(JORDAN.password);
  await theirs.locator('#login-submit').click();
  await expect(userMenu(theirs)).toHaveText(JORDAN.name);
  // Not an admin: the launcher and their account, nothing else.
  await expect(theirs.locator('#nav a')).toHaveText(['Apps']);
  await theirs.goto('/#/users');
  await expect(theirs.locator('#app-tiles')).toBeVisible();
  expect((await theirs.request.post('/api/users', { data: { name: 'Mallory' } })).status()).toBe(403);
  expect((await theirs.request.get('/api/tokens')).status()).toBe(403);
  // Every app is theirs to use, though.
  await theirs.goto('/fake/');
  await expect(theirs.locator('#hello')).toHaveText(`Hello, ${JORDAN.name}`);
  await ctx.close();

  await page.reload();
  await expect(row(page, JORDAN.name).locator('[data-col="has_password"]')).toHaveText('set');
  expect(errors).toEqual([]);
});

test('the rules: the last admin, virtual users, yourself', async ({ page }) => {
  await logIn(page);
  await page.goto('/#/users');
  const alex = row(page, ALEX.name), jordan = row(page, JORDAN.name);

  // You cannot delete yourself or make yourself virtual, and the only admin stays one.
  await expect(alex.locator('.delete')).toBeDisabled();
  await expect(alex.locator('[data-col="is_virtual"] input')).toBeDisabled();
  await alex.locator('[data-col="is_admin"] input').click();
  await expect(page.locator('#toast')).toContainText('only admin');
  await expect(alex.locator('[data-col="is_admin"] input')).toBeChecked();

  // Another admin: that hands out the right to run updates, so the portal
  // asks for your own password again. Putting the dialog away changes nothing.
  const isAdmin = async () => (await (await page.request.get('/api/users')).json()).find((u) => u.name === JORDAN.name).is_admin;
  await jordan.locator('[data-col="is_admin"] input').click();
  await expect(page.locator('#confirm-dialog')).toContainText(`Make ${JORDAN.name} an admin?`);
  await page.locator('#confirm-dialog .modal-foot button', { hasText: 'Cancel' }).click();
  await expect(page.locator('#toast')).toContainText('Nothing was changed');
  await expect(jordan.locator('[data-col="is_admin"] input')).not.toBeChecked();
  expect(await isAdmin()).toBe(false);
  // A wrong password keeps the dialog open; the right one does it.
  await jordan.locator('[data-col="is_admin"] input').click();
  await page.locator('#confirm-password').fill('not it');
  await page.locator('#confirm-password').press('Enter');
  await expect(page.locator('#confirm-dialog .login-error')).toHaveText('Wrong password.');
  expect(await isAdmin()).toBe(false);
  await page.locator('#confirm-password').fill(ALEX.password);
  await page.locator('#confirm-password').press('Enter');
  await expect(page.locator('#confirm-dialog')).toHaveCount(0);
  await expect(jordan.locator('[data-col="is_admin"] input')).toBeChecked();
  // An admin's password is not reset without it either.
  await jordan.locator('.reset-password').click();
  await expect(page.locator('#confirm-dialog')).toContainText(`${JORDAN.name} is an admin`);
  await page.locator('#confirm-dialog .modal-foot button', { hasText: 'Cancel' }).click();
  await expect(jordan.locator('[data-col="has_password"]')).toHaveText('set');
  // And back: taking the right away asks nothing.
  await expect(async () => {
    const users = await (await page.request.get('/api/users')).json();
    expect(users.find((u) => u.name === JORDAN.name).is_admin).toBe(true);
  }).toPass();
  await jordan.locator('[data-col="is_admin"] input').uncheck();
  await expect(async () => {
    const users = await (await page.request.get('/api/users')).json();
    expect(users.find((u) => u.name === JORDAN.name).is_admin).toBe(false);
  }).toPass();

  // A virtual user: an owner that is not a person. Not on the login page, never an admin.
  await page.locator('#btn-new-user').click();
  const draft = page.locator('.ref-table .row.new');
  await draft.locator('[data-col="name"] input').fill('Joint');
  await draft.locator('[data-col="is_virtual"] input').check();
  await draft.locator('[data-col="name"] input').press('Enter');
  const joint = row(page, 'Joint');
  await expect(joint.locator('[data-col="has_password"]')).toHaveText('cannot log in');
  await expect(joint.locator('[data-col="is_admin"] input')).toBeDisabled();
  await expect(joint.locator('.reset-password')).toBeDisabled();
  const session = await (await page.request.get('/api/session')).json();
  expect(session.users.map((u) => u.name).sort()).toEqual([ALEX.name, JORDAN.name]);

  // A colour of their own.
  await joint.locator('[data-col="color"]').locator('button, input').first().click();
  await page.locator('.popover [data-color="#59a14f"], .popover button[title="#59a14f"]').first().click();
  await expect(async () => {
    const users = await (await page.request.get('/api/users')).json();
    expect(users.find((u) => u.name === 'Joint').color).toBe('#59a14f');
  }).toPass();

  // Deleting asks first.
  page.once('dialog', (d) => d.accept());
  await joint.locator('.delete').click();
  await expect(joint).toHaveCount(0);
});

test('resetting a password logs the person out and lets them choose again', async ({ page, browser }) => {
  await logIn(page);
  const ctx = await browser.newContext({ ignoreHTTPSErrors: true });
  const theirs = await ctx.newPage();
  await logIn(theirs, JORDAN);
  await theirs.goto('/');
  await expect(userMenu(theirs)).toHaveText(JORDAN.name);

  await page.goto('/#/users');
  await row(page, JORDAN.name).locator('.reset-password').click();
  await expect(page.locator('.modal')).toContainText('chooses a new password');
  await page.locator('.modal-foot button', { hasText: 'Reset password' }).click();
  await expect(row(page, JORDAN.name).locator('[data-col="has_password"]')).toHaveText('not chosen yet');
  await expect(row(page, JORDAN.name).locator('.reset-password')).toBeDisabled();

  // Their session is over; the login page asks for a new password.
  await theirs.reload();
  await expect(theirs.locator('#login-title')).toHaveText('Log in');
  await theirs.locator('#login-user').selectOption({ label: JORDAN.name });
  await expect(theirs.locator('#login-submit')).toHaveText('Set password and log in');
  await theirs.locator('#login-password').fill(JORDAN.password);
  await theirs.locator('#login-confirm').fill(JORDAN.password);
  await theirs.locator('#login-submit').click();
  await expect(userMenu(theirs)).toHaveText(JORDAN.name);
  await ctx.close();
});

test('your account: name, colour and password', async ({ page }) => {
  const errors = watchErrors(page);
  await logIn(page, JORDAN);
  await page.goto('/');
  await userMenu(page).click();
  await page.getByRole('menuitem', { name: 'Account…' }).click();
  await expect(page).toHaveTitle('Account · Burrow');

  // The name: saved as it changes, and the title bar follows.
  await page.locator('#account-name').fill('Jordan B');
  await page.locator('#account-name').press('Enter');
  await expect(userMenu(page)).toHaveText('Jordan B');
  await expect(page.locator('#account-chip')).toHaveText('Jordan B');
  await page.locator('#account-name').fill(JORDAN.name);
  await page.locator('#account-name').press('Enter');
  await expect(userMenu(page)).toHaveText(JORDAN.name);

  // The colour: a swatch, and back to automatic.
  await page.locator('.swatch[data-color="#e15759"]').click();
  await expect(page.locator('.swatch[data-color="#e15759"]')).toHaveAttribute('aria-pressed', 'true');
  await expect(userMenu(page)).toHaveCSS('background-color', 'rgb(225, 87, 89)');
  await page.locator('#account-color-auto').click();
  await expect(page.locator('#account-color-auto')).toHaveAttribute('aria-pressed', 'true');
  await expect(userMenu(page)).not.toHaveCSS('background-color', 'rgb(225, 87, 89)');

  // The password: the current one is asked for, and checked.
  await page.locator('#pw-current').fill('not it');
  await page.locator('#pw-new').fill('a new password');
  await page.locator('#pw-confirm').fill('a different one');
  await page.locator('#pw-submit').click();
  await expect(page.locator('#pw-error')).toHaveText('The two new passwords are not the same.');
  await page.locator('#pw-confirm').fill('a new password');
  await page.locator('#pw-submit').click();
  await expect(page.locator('#pw-error')).toHaveText('The current password is wrong');
  await page.locator('#pw-current').fill(JORDAN.password);
  await page.locator('#pw-submit').click();
  await expect(page.locator('#toast')).toHaveText('Password changed.');
  await expect(page.locator('#pw-new')).toHaveValue('');

  // The new one works, the old one does not; then back to the one the other tests know.
  const session = await (await page.request.get('/api/session')).json();
  const id = session.users.find((u) => u.name === JORDAN.name).id;
  expect((await page.request.post('/api/auth/login', { data: { user_id: id, password: JORDAN.password } })).status()).toBe(401);
  expect((await page.request.post('/api/auth/login', { data: { user_id: id, password: 'a new password' } })).status()).toBe(200);
  expect((await page.request.post('/api/auth/password', { data: { current_password: 'a new password', new_password: JORDAN.password } })).status()).toBe(204);
  // The one expected error: the browser logs the 400 of the wrong current password.
  expect(errors.filter((e) => !/400/.test(e))).toEqual([]);
});
