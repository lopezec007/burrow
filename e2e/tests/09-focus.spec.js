// Keyboard focus on a checkbox or radio button (ui/css/base.css): the shared
// stylesheet takes the outline off focused inputs and colours their border,
// which these do not show; before 0.4.1 tabbing onto one left no mark.
import { test, expect } from '@playwright/test';
import { logIn } from '../helpers.js';

for (const scheme of ['light', 'dark']) {
  test(`a checkbox or radio button reached by Tab shows a focus ring (${scheme})`, async ({ browser }) => {
    const ctx = await browser.newContext({ ignoreHTTPSErrors: true, colorScheme: scheme });
    const page = await ctx.newPage();
    await logIn(page);
    await page.goto('/fake/#/table');
    await expect(page.locator('#band-table .row').first()).toBeAttached();
    // The app's own stylesheets are what style these: nothing of this test's.
    await page.evaluate(() => {
      const box = document.createElement('div');
      box.id = 'focus-probe';
      box.innerHTML = '<input type="text" id="fp-text"><input type="checkbox" id="fp-check"><input type="radio" id="fp-radio">';
      document.querySelector('main').prepend(box);
    });
    const ring = (id) => page.locator(id).evaluate((e) => {
      const s = getComputedStyle(e);
      return { style: s.outlineStyle, width: s.outlineWidth, focused: e === document.activeElement, keyboard: e.matches(':focus-visible') };
    });
    await page.locator('#fp-text').focus();
    await page.keyboard.press('Tab');
    expect(await ring('#fp-check')).toEqual({ style: 'solid', width: '2px', focused: true, keyboard: true });
    await page.keyboard.press('Tab');
    expect(await ring('#fp-radio')).toEqual({ style: 'solid', width: '2px', focused: true, keyboard: true });
    // A text box keeps its coloured border instead, and a box clicked with the mouse is not ringed in Chromium or Firefox.
    await page.locator('#fp-text').focus();
    expect((await ring('#fp-text')).style).toBe('none');
    await ctx.close();
  });
}
