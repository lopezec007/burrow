// A second page, to arrive at through a link with a fragment.
import { el } from '../../_ui/js/util.js';

export function mount(ctx) {
  ctx.main.append(el('h1', { id: 'other' }, `Other page, x=${ctx.params.get('x') || ''}`));
}
