// The frame every app is laid out in: the title bar is a row above <main>,
// which alone scrolls. The bar never moves and is always as wide as the
// window; it lays itself out by what is in it (the page's controls beside
// the pages when they fit there on one line, else on a line of their own;
// the pages below the name when even they do not fit), never raggedly; and
// the keys that scroll a page scroll <main> wherever the focus is.
import { test, expect } from '@playwright/test';
import { logIn } from '../helpers.js';

/** Where the title bar's parts are, and what the bar says of itself. */
const bar = (page) => page.evaluate(() => {
  const r = (e) => { const b = e.getBoundingClientRect(); return { left: Math.round(b.left), right: Math.round(b.right), top: Math.round(b.top), bottom: Math.round(b.bottom), mid: Math.round((b.top + b.bottom) / 2) }; };
  const topbar = document.querySelector('.topbar');
  const shown = (sel) => [...topbar.querySelectorAll(sel)].filter((e) => e.offsetWidth > 0 && e.offsetHeight > 0).map(r);
  return {
    cls: [...topbar.classList].filter((c) => c !== 'topbar').sort().join(' '),
    bar: r(topbar), overflows: topbar.scrollWidth > topbar.clientWidth + 1 || document.documentElement.scrollWidth > window.innerWidth,
    lead: r(topbar.querySelector('.topbar-lead')), nav: r(topbar.querySelector('.nav')), side: r(topbar.querySelector('.topbar-side')),
    pages: shown('.nav a'), tools: shown('.fake-tool, #fake-filter, #fake-count'),
    main: r(document.querySelector('main')), window: { w: window.innerWidth, h: window.innerHeight },
  };
});
/** How many lines a set of boxes is on (by their middles). */
const lines = (boxes) => new Set(boxes.map((b) => Math.round(b.mid / 8))).size;

test.beforeEach(async ({ page }) => { await logIn(page); });

test('everything on one line when it fits; the page\'s controls on a line of their own when they do not', async ({ page }) => {
  await page.setViewportSize({ width: 1300, height: 800 });
  await page.goto('/fake/#/table?tools=3');
  await expect(page.locator('.fake-tool')).toHaveCount(3);
  await expect.poll(async () => (await bar(page)).cls).toBe('');
  let b = await bar(page);
  expect(lines([b.lead, b.nav, b.side, ...b.tools]), 'one line').toBe(1);
  expect(b.bar.bottom - b.bar.top).toBe(49);
  expect(b.tools[0].left).toBeGreaterThan(b.nav.right);
  expect(b.tools.at(-1).right).toBeLessThan(b.side.left);

  // More controls than fit beside the pages: all of them below, on one line, the window's whole width.
  await page.goto('/fake/#/table?tools=11');
  await expect(page.locator('.fake-tool')).toHaveCount(11);
  await expect.poll(async () => (await bar(page)).cls).toBe('stacked');
  b = await bar(page);
  expect(lines([b.lead, b.nav, b.side]), 'the name, the pages and the user stay on the first line').toBe(1);
  expect(lines(b.tools), 'the controls on one line of their own').toBe(1);
  expect(b.tools[0].top).toBeGreaterThanOrEqual(b.nav.bottom);
  expect(b.tools[0].left, 'from the bar\'s left edge').toBe(b.lead.left);
  expect(b.side.right).toBe(b.bar.right - 16);
  expect(b.overflows).toBe(false);

  // A page with none: no line kept for them.
  await page.goto('/fake/#/other');
  await expect(page.locator('h1#other')).toBeVisible();
  await expect.poll(async () => (await bar(page)).cls).toBe('');
  expect((await bar(page)).bar.bottom).toBe(49);
});

test('at no width are the controls half beside the pages and half below', async ({ page }) => {
  await page.setViewportSize({ width: 1500, height: 700 });
  await page.goto('/fake/?pages=4#/table?tools=6'); // six pages in the navigation
  await expect(page.locator('.fake-tool')).toHaveCount(6);
  await expect(page.locator('#nav a')).toHaveCount(6);
  const seen = new Set();
  for (let width = 1500; width >= 320; width -= 20) {
    await page.setViewportSize({ width, height: 700 });
    await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
    const b = await bar(page);
    seen.add(b.cls);
    const at = `at ${width}px (${b.cls || 'one line'})`;
    expect(b.overflows, `nothing reaches past the window ${at}`).toBe(false);
    expect(b.bar.right - b.bar.left, `the bar is the window's width ${at}`).toBe(width);
    expect(lines(b.pages), `the pages on one line ${at}`).toBe(1);
    expect(lines([b.lead, b.side]), `the name and the user on the first line ${at}`).toBe(1);
    if (b.cls === '') {
      expect(lines([b.lead, b.nav, b.side, ...b.tools]), `one line ${at}`).toBe(1);
    } else {
      // Below the pages, all of them; on one line there while the window is wide enough for that.
      for (const t of b.tools) expect(t.top, `a control below the pages ${at}`).toBeGreaterThanOrEqual(b.nav.bottom);
      if (width >= 900) expect(lines(b.tools), `the controls on one line ${at}`).toBe(1);
    }
    if (b.cls.includes('nav-below')) expect(b.nav.top, `the pages below the name ${at}`).toBeGreaterThanOrEqual(b.lead.bottom);
    else expect(lines([b.lead, b.nav]), `the pages beside the name ${at}`).toBe(1);
    // The page starts a gap below the bar, whatever the bar's height.
    expect(b.main.top).toBe(b.bar.bottom);
  }
  expect([...seen].sort()).toEqual(['', 'nav-below stacked', 'stacked']);
  // And back: widening undoes it.
  await page.setViewportSize({ width: 1500, height: 700 });
  await expect.poll(async () => (await bar(page)).cls).toBe('');
});

test('a lone button after a spacer is beside the pages, level with them, or on its own line: never a little lower', async ({ page }) => {
  await page.setViewportSize({ width: 900, height: 700 });
  await page.goto('/fake/?pages=2#/table?lone=1');
  await expect(page.locator('.fake-tool')).toHaveCount(1);
  const seen = new Set();
  for (let width = 900; width >= 320; width -= 4) {
    await page.setViewportSize({ width, height: 700 });
    await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
    const b = await bar(page);
    seen.add(b.cls);
    const at = `at ${width}px (${b.cls || 'one line'})`;
    expect(b.overflows, `nothing reaches past the window ${at}`).toBe(false);
    const [tool] = b.tools;
    if (b.cls === '') expect(Math.abs(tool.mid - b.nav.mid), `the button level with the pages ${at}`).toBeLessThanOrEqual(1);
    else expect(tool.top, `the button below the pages ${at}`).toBeGreaterThanOrEqual(b.nav.bottom);
  }
  expect(seen.has(''), 'it was beside the pages at some width').toBe(true);
  expect([...seen].some((c) => c.includes('stacked')), 'and on its own line at another').toBe(true);
});

test('a panel hanging from a control changes nothing of the bar: it takes none of the toolbar\'s room', async ({ page }) => {
  // An app's filter panel or sort menu is in the toolbar's tree, positioned
  // out of its flow. Counted as a control it was a very tall one, so controls
  // that had wrapped beside the pages passed for one line of them and lost
  // their own line while it was open; and one reaching past the toolbar's end
  // passed for controls that do not fit, and sent them to a line of their own.
  await page.setViewportSize({ width: 1500, height: 700 });
  await page.goto('/fake/?pages=2#/table?tools=5&panel=1');
  await expect(page.locator('.fake-tool')).toHaveCount(6);
  const frames = () => page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
  const panel = () => page.evaluate(() => {
    const p = document.querySelector('#fake-panel').getBoundingClientRect(), t = document.querySelector('#toolbar').getBoundingClientRect();
    const b = document.querySelector('#fake-panel-btn').getBoundingClientRect();
    return { past: Math.round(p.right - t.right), height: Math.round(p.height), line: Math.round(b.height), under: Math.round(p.top - b.bottom), left: Math.round(p.left - b.left) };
  });
  const seen = { tall: new Set(), wide: new Set() };
  for (let width = 1500; width >= 320; width -= 20) {
    await page.setViewportSize({ width, height: 700 });
    await frames();
    const rest = await bar(page);
    const at = `at ${width}px (${rest.cls || 'one line'})`;
    await page.locator('#fake-panel-btn').click();
    await expect(page.locator('#fake-panel')).toBeVisible();
    await frames();
    const open = await bar(page);
    const p = await panel();
    expect(p.height, 'the panel is far taller than a line of controls').toBeGreaterThan(8 * p.line);
    expect([p.under, p.left], `the panel hangs under its button ${at}`).toEqual([4, 0]);
    expect(open.cls, `the same layout with the panel open ${at}`).toBe(rest.cls);
    expect({ bar: open.bar, lead: open.lead, nav: open.nav, side: open.side, tools: open.tools }, `nothing moved ${at}`)
      .toEqual({ bar: rest.bar, lead: rest.lead, nav: rest.nav, side: rest.side, tools: rest.tools });
    seen.tall.add(rest.cls);
    if (p.past > 1) seen.wide.add(rest.cls);
    // The width changing under an open panel is laid out as it is under a closed one.
    await page.setViewportSize({ width: width - 10, height: 700 });
    await frames();
    const narrower = (await bar(page)).cls;
    await page.locator('#fake-panel-btn').click();
    await expect(page.locator('#fake-panel')).toBeHidden();
    await frames();
    expect((await bar(page)).cls, `the same layout once it is shut, 10px narrower than ${width}px`).toBe(narrower);
  }
  // Tried in every layout, and reaching past the toolbar's end while the controls were beside the pages.
  expect([...seen.tall].sort()).toEqual(['', 'nav-below stacked', 'stacked']);
  expect(seen.wide.has(''), 'the panel reached past the end of a toolbar beside the pages').toBe(true);
});

test('a phone: the name and the user, then the pages, then the controls', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 800 });
  await page.goto('/fake/?pages=4#/table?tools=2');
  await expect(page.locator('.fake-tool')).toHaveCount(2);
  await expect.poll(async () => (await bar(page)).cls).toBe('nav-below stacked');
  const b = await bar(page);
  expect(lines([b.lead, b.side])).toBe(1);
  expect(b.side.right).toBe(390 - 10);
  expect(b.nav.top).toBeGreaterThanOrEqual(b.lead.bottom);
  expect(b.tools[0].top).toBeGreaterThanOrEqual(b.nav.bottom);
  expect(b.overflows).toBe(false);
  // Without controls there are two lines, not three.
  await page.goto('/fake/?pages=4#/other');
  await expect(page.locator('h1#other')).toBeVisible();
  await expect.poll(async () => (await bar(page)).cls).toBe('nav-below');
  expect((await bar(page)).bar.bottom).toBeLessThan(b.bar.bottom - 20);
});

test('the title bar stays where it is, as wide as the window, however the page is scrolled', async ({ page }) => {
  await page.setViewportSize({ width: 700, height: 600 }); // the table is wider than this: the page scrolls sideways too
  await page.goto('/fake/#/table?tools=2');
  await expect(page.locator('#band-table .row').nth(100)).toBeAttached();
  const rest = await bar(page);
  expect(rest.bar).toMatchObject({ left: 0, top: 0, right: 700 });
  expect(rest.main.bottom).toBe(600);
  for (const [x, y] of [[0, 900], [400, 900], [400, 0], [0, 0]]) {
    await page.evaluate(([x, y]) => document.querySelector('main').scrollTo(x, y), [x, y]);
    const now = await bar(page);
    expect({ bar: now.bar, lead: now.lead, nav: now.nav, side: now.side, tools: now.tools }, `scrolled to ${x}, ${y}`)
      .toEqual({ bar: rest.bar, lead: rest.lead, nav: rest.nav, side: rest.side, tools: rest.tools });
    expect(await page.evaluate(() => [window.scrollX, window.scrollY])).toEqual([0, 0]);
  }
});

test('the scrolling keys scroll the page wherever the focus is; a new page starts at its top', async ({ page }) => {
  await page.setViewportSize({ width: 1300, height: 700 });
  await page.goto('/fake/#/table?tools=2');
  await expect(page.locator('#band-table .row').nth(100)).toBeAttached();
  const top = () => page.evaluate(() => Math.round(document.querySelector('main').scrollTop));
  // The focus on nothing.
  await page.evaluate(() => document.activeElement && document.activeElement.blur());
  await page.keyboard.press('PageDown');
  await expect.poll(top).toBeGreaterThan(400);
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('End');
  await expect.poll(async () => page.evaluate(() => { const m = document.querySelector('main'); return Math.round(m.scrollHeight - m.scrollTop - m.clientHeight); })).toBeLessThanOrEqual(1);
  await page.keyboard.press('Home');
  await expect.poll(top).toBe(0);
  await page.keyboard.press('Space');
  await expect.poll(top).toBeGreaterThan(400);
  await page.keyboard.press('Shift+Space');
  await expect.poll(top).toBe(0);
  // On a link of the title bar: Page Down scrolls; Space would press it, and is left alone.
  await page.locator('#nav a', { hasText: 'Home' }).focus();
  await page.keyboard.press('PageDown');
  await expect.poll(top).toBeGreaterThan(400);
  await page.keyboard.press('Home');
  await expect.poll(top).toBe(0);
  // In a field of the title bar the keys are the field's.
  await page.locator('#fake-filter').focus();
  await page.keyboard.type('a b');
  await page.keyboard.press('End');
  await expect(page.locator('#fake-filter')).toHaveValue('a b');
  expect(await top()).toBe(0);
  // Scrolled down, then to another page and back: each starts at its top.
  await page.evaluate(() => document.querySelector('main').scrollTo(0, 1200));
  await page.locator('#nav a', { hasText: 'Other' }).click();
  await expect(page.locator('h1#other')).toBeVisible();
  expect(await top()).toBe(0);
  await page.goBack();
  await expect(page.locator('#band-table .row').nth(100)).toBeAttached();
  expect(await top()).toBe(0);
});
