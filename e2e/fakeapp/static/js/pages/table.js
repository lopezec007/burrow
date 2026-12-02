// A long table that starts the page, with the pinned header band, for the
// test of what may lie over the band (07-band.spec.js). Its rows are a loud
// colour, so that any of them showing between the title bar and the band is
// plain to see, and it is wider than a phone, so the page scrolls sideways.
import { el } from '../../_ui/js/util.js';

const COLS = 7;

export function mount(ctx) {
  const cells = (text) => Array.from({ length: COLS }, (_, i) => el('div', { role: 'cell' }, text(i + 1)));
  const table = el('div', { class: 'table', id: 'band-table', role: 'table', 'aria-label': 'Rows' },
    el('div', { class: 'row header', role: 'row' }, cells((i) => `Column ${i}`)));
  table.style.setProperty('--cols', `repeat(${COLS}, minmax(150px, 1fr))`);
  for (let r = 1; r <= 120; r++) {
    table.append(el('div', { class: 'row', role: 'row', style: { background: '#e0218a', color: '#ffffff' } }, cells((i) => `Row ${r}, cell ${i}`)));
  }
  ctx.main.append(table);
}
