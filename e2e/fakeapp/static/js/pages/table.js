// A long table that starts the page, with the pinned header band, for the
// test of what may lie over the band (07-band.spec.js). Its rows are a loud
// colour, so that any of them showing between the title bar and the band is
// plain to see, and it is wider than a phone, so the page scrolls sideways.
//
// #/table?tools=N puts N controls and a filter box in the title bar, for the
// test of how the bar lays itself out (12-frame.spec.js).
import { el } from '../../_ui/js/util.js';

const COLS = 7;

export function mount(ctx) {
  const tools = Number(ctx.params.get('tools')) || 0;
  // #/table?lone=1: nothing but a spacer and one small button, as a page with only a Refresh has.
  if (ctx.params.get('lone')) ctx.toolbar.append(el('span', { class: 'spacer' }), el('button', { class: 'fake-tool icon-only', title: 'Refresh' }, 'Refresh'));
  if (tools) {
    ctx.toolbar.append(el('input', { class: 'filter-box', id: 'fake-filter', type: 'search', placeholder: 'Filter', 'aria-label': 'Filter' }));
    for (let i = 1; i <= tools; i++) ctx.toolbar.append(el('button', { class: 'fake-tool' }, `Control ${i}`));
    ctx.toolbar.append(el('span', { class: 'spacer' }), el('span', { class: 'label', id: 'fake-count' }, '120 rows'));
  }
  const cells = (text) => Array.from({ length: COLS }, (_, i) => el('div', { role: 'cell' }, text(i + 1)));
  const table = el('div', { class: 'table', id: 'band-table', role: 'table', 'aria-label': 'Rows' },
    el('div', { class: 'row header', role: 'row' }, cells((i) => `Column ${i}`)));
  table.style.setProperty('--cols', `repeat(${COLS}, minmax(150px, 1fr))`);
  for (let r = 1; r <= 120; r++) {
    table.append(el('div', { class: 'row', role: 'row', style: { background: '#e0218a', color: '#ffffff' } }, cells((i) => `Row ${r}, cell ${i}`)));
  }
  ctx.main.append(table);
}
