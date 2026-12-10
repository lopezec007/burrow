// The pinned header band of a table that starts a page (an app's, behind the
// portal): it rests where it is pinned and never moves, its frame is whole at
// rest and pinned, and nothing shows between it and the title bar while rows
// scroll beneath it.
//
// The band is pinned against the top of <main>, which is what scrolls, a gap
// below the title bar; the band's own ::after keeps that gap in the page's
// colour over the rows passing under it. (Until 0.7 the page scrolled under
// a fixed title bar and two strips of page colour hid the rows: where a CSS
// pixel is not a whole number of device pixels, zoom 90%, 110%, a screen
// scaled to 125%, a strip's edge was rounded onto the band's top border,
// which faded or went. The scales are still tried here.)
import { test, expect } from '@playwright/test';
import { logIn } from '../helpers.js';

/** Where the band and the title bar are; the frame is drawn 1px outside the header row. */
const measure = (page) => page.locator('#band-table .row.header').evaluate((h) => {
  const r = h.getBoundingClientRect();
  return { frame: r.top - 1, left: r.left - 1, right: r.right + 1, titleBar: document.querySelector('.topbar').getBoundingClientRect().bottom };
});

/**
 * The band's top edge and corners: the border, the 3px of its shadow above
 * it, and the 2px below it. (Lower, the table's own side border passes under
 * the band's rounded corners when it is pinned, as it should.)
 */
const edge = (page, m, width) => page.screenshot({
  clip: { x: Math.max(0, m.left - 3), y: m.frame - 3, width: Math.min(width, m.right + 3) - Math.max(0, m.left - 3), height: 6 },
  scale: 'device', animations: 'disabled', caret: 'hide',
});

/** The same without its rounded corners, as much of it as the window shows. */
const straight = (page, m, width) => page.screenshot({
  clip: { x: Math.max(0, m.left) + 8, y: m.frame - 3, width: Math.min(width, m.right) - Math.max(0, m.left) - 16, height: 6 },
  scale: 'device', animations: 'disabled', caret: 'hide',
});

/** A rounded corner of the band and what is around it, left (side < 0) or right. */
const corner = (page, m, side) => page.screenshot({
  clip: { x: side < 0 ? m.left - 3 : m.right - 11, y: m.frame - 3, width: 14, height: 14 },
  scale: 'device', animations: 'disabled', caret: 'hide',
});

/** How many pixels of a screenshot are the table rows' loud pink, or near it. */
const pink = (page, png) => page.evaluate(async (b64) => {
  const bytes = Uint8Array.from(atob(b64), (c) => c.charCodeAt(0));
  const img = await createImageBitmap(new Blob([bytes], { type: 'image/png' }));
  const canvas = new OffscreenCanvas(img.width, img.height);
  const g = canvas.getContext('2d');
  g.drawImage(img, 0, 0);
  const d = g.getImageData(0, 0, img.width, img.height).data;
  let n = 0;
  for (let i = 0; i < d.length; i += 4) if (d[i] - d[i + 1] > 60) n++;
  return n;
}, png.toString('base64'));

/** The gap between the title bar and the band, the whole width of the window. */
const gap = (page, m, width) => page.screenshot({
  clip: { x: 0, y: m.titleBar + 1, width, height: m.frame - 3 - m.titleBar - 1 },
  scale: 'device', animations: 'disabled', caret: 'hide',
});

const settle = (page) => page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
/** Scroll the page: <main>. */
async function scrollTo(page, x, y) {
  await page.evaluate(([x, y]) => document.querySelector('main').scrollTo(x, y), [x, y]);
  await settle(page);
}
const scrollTop = (page) => page.evaluate(() => document.querySelector('main').scrollTop);

for (const scheme of ['light', 'dark']) {
  for (const [width, height, scale] of [[1300, 800, 1], [1300, 800, 1.25], [400, 800, 1], [400, 800, 1.1]]) {
    test(`a table's pinned band is whole, at rest and pinned (${width}x${height} at ${scale}x, ${scheme})`, async ({ browser }) => {
      const ctx = await browser.newContext({ ignoreHTTPSErrors: true, colorScheme: scheme, viewport: { width, height }, deviceScaleFactor: scale });
      const page = await ctx.newPage();
      await logIn(page);
      await page.goto('/fake/#/table');
      await expect(page.locator('#band-table .row').nth(100)).toBeAttached();
      await expect.poll(async () => { const m = await measure(page); return m.frame - m.titleBar; }).toBeGreaterThan(10);
      const m = await measure(page);
      const sideways = width < 1000; // the table is wider than the window: the right corner is off to the side

      // Above the band's frame is the gap, which is the page's (<main> or
      // the table in it: the band's ::after, which is there, takes no
      // pointer); the frame is the band's. (1.5px above: Chromium rounds
      // the point it is given, Firefox truncates it.)
      const hit = await page.evaluate(({ frame, left, titleBar }) => {
        const x = Math.max(left, 0) + 40;
        const at = (y) => { const e = document.elementFromPoint(x, y); return e && e.closest('.topbar') ? 'title bar' : e && e.closest('.row.header') ? 'band' : e && e.closest('main') ? 'main' : e ? e.tagName.toLowerCase() : 'nothing'; };
        return { bar: at(titleBar - 2), gap: at(titleBar + 2), above: at(frame - 1.5), frame: at(frame + 0.5) };
      }, m);
      expect(hit).toEqual({ bar: 'title bar', gap: 'main', above: 'main', frame: 'band' });
      // The gap is the page's own, whatever the title bar's height: 12px, and the frame's 1px.
      expect(Math.round((m.frame - m.titleBar) * 100) / 100).toBe(12);

      // Both ends of the edge: with the page scrolled sideways for the right
      // one when the table is wider than the window.
      const shots = async () => {
        const out = { edges: [await edge(page, m, width)], straights: [await straight(page, m, width)], corners: [await corner(page, m, -1)] };
        if (sideways) {
          await scrollTo(page, m.right - width + 20, await scrollTop(page));
          const right = await measure(page);
          out.edges.push(await edge(page, right, width));
          out.straights.push(await straight(page, right, width));
          out.corners.push(await corner(page, right, 1));
          await scrollTo(page, 0, await scrollTop(page));
        } else {
          out.corners.push(await corner(page, m, 1));
        }
        return out;
      };
      const same = (a, b) => a.map((png, i) => png.equals(b[i]));
      const pinks = async (pngs) => { const n = []; for (const png of pngs) n.push(await pink(page, png)); return n; };
      const rest = await shots();

      // Pinned, rows passing beneath: the edge is as it was at rest, and
      // nothing of the rows shows at its corners nor in the gap above it,
      // straight and scrolled sideways. (Exactly as at rest but for the
      // corners, where the table's side border now passes under the band's
      // rounded ones: at a fractional scale a pixel or two is shaded so.)
      const emptyGap = await gap(page, m, width);
      // (Scrolled a pixel at a time first: the band does not move at all.)
      for (const y of [1, 2, 3, 5, 12, 13]) {
        await scrollTo(page, 0, y);
        expect(await measure(page), `the band, with the page scrolled ${y}px`).toEqual(m);
      }
      await scrollTo(page, 0, 1500);
      expect(await scrollTop(page)).toBe(1500);
      expect(await page.evaluate(() => window.scrollY), 'the window itself does not scroll').toBe(0);
      expect(await measure(page)).toEqual(m);
      const pinned = await shots();
      expect(same(pinned.straights, rest.straights), 'the band pinned, beside the band at rest').toEqual(rest.straights.map(() => true));
      expect(await pinks(pinned.corners), 'the rows, at the band\'s corners').toEqual([0, 0]);
      expect((await gap(page, m, width)).equals(emptyGap), 'nothing shows between the title bar and the band').toBe(true);
      // (Which they would, were it not for the band's ::after.)
      const unguarded = await page.addStyleTag({ content: '.row.header::after { visibility: hidden !important; }' });
      await settle(page);
      expect(Math.min(...await pinks((await shots()).corners)), 'the rows, at the corners, without the band\'s ::after').toBeGreaterThan(0);
      await unguarded.evaluate((s) => s.remove());
      await settle(page);
      if (sideways) {
        await scrollTo(page, 600, 0);
        const emptySideways = await gap(page, m, width);
        await scrollTo(page, 600, 1500);
        expect((await gap(page, m, width)).equals(emptySideways), 'nor with the page scrolled sideways').toBe(true);
      }
      await ctx.close();
    });
  }
}
