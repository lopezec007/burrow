// The combo box's list (ui/js/widgets.js) closes when its box loses the
// focus. A box taken off the page with the list open gets no blur in Firefox:
// before 0.7.3 the list stayed, and at the next scroll sat in the window's
// top-left corner ("No matches"), for good.
import { test, expect } from '@playwright/test';
import { logIn } from '../helpers.js';

test('a combo box taken off the page with its list open takes the list with it', async ({ page }) => {
  await logIn(page);
  await page.goto('/fake/#/table');
  await expect(page.locator('#band-table .row').first()).toBeAttached();
  // The app's own copy of the shared widgets: nothing of this test's.
  await page.evaluate(async () => {
    const { combo } = await import(new URL('_ui/js/widgets.js', document.baseURI).href);
    window.__picked = [];
    const c = combo({ options: [{ value: 1, label: 'Apple' }, { value: 2, label: 'Pear' }], value: 1, onChange: (v) => window.__picked.push(v) });
    c.el.id = 'combo-probe';
    document.querySelector('main').prepend(c.el);
  });
  const input = page.locator('#combo-probe input');
  const list = page.locator('.combo-pop');

  // Open as ever while the box is there and has the focus, frame after frame.
  await input.click();
  await page.keyboard.type('zzz');
  await expect(list).toContainText('No matches');
  await page.waitForTimeout(200);
  await expect(list).toHaveCount(1);

  // The box goes (a row removed, a page left): so does the list, and nothing was picked.
  await page.evaluate(() => document.getElementById('combo-probe').remove());
  await expect(list).toHaveCount(0);
  await page.mouse.wheel(0, 200);
  await expect(list).toHaveCount(0);
  expect(await page.evaluate(() => window.__picked)).toEqual([]);

  // A name typed out in full counts as picked when the box is left, this way too (as on a blur).
  await page.evaluate(() => document.querySelector('main').prepend(Object.assign(document.createElement('span'), { id: 'combo-probe' })));
  await page.evaluate(async () => {
    const { combo } = await import(new URL('_ui/js/widgets.js', document.baseURI).href);
    const c = combo({ options: [{ value: 1, label: 'Apple' }, { value: 2, label: 'Pear' }], value: 1, onChange: (v) => window.__picked.push(v) });
    document.getElementById('combo-probe').append(c.el);
  });
  await input.click();
  await input.fill('pear');
  await expect(list).toHaveCount(1);
  await page.evaluate(() => document.getElementById('combo-probe').remove());
  await expect(list).toHaveCount(0);
  expect(await page.evaluate(() => window.__picked)).toEqual([2]);
});
