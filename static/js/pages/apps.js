// The launcher: a tile for each app behind the portal, with what it runs and
// whether it answers. The tiles are links (open one in a new tab like any
// other); the list is asked for again each time the page is shown and every
// so often after that (sooner while an app is down), so an app that has just
// been installed or started turns up by itself.

import { el } from '../../_ui/js/util.js';
import { svgDataURL } from '../../_ui/js/icons.js';
import { api } from '../api.js';

function tile(a) {
  const icon = a.icon
    // An <img>: whatever the SVG holds, nothing in it can run.
    ? el('img', { class: 'app-icon', src: svgDataURL(a.icon), alt: '', width: 52, height: 52 })
    : el('span', { class: 'app-icon none', 'aria-hidden': 'true' }, (a.title || a.name).slice(0, 1).toUpperCase());
  return el('a', {
    class: `app-tile${a.up ? '' : ' down'}`, href: a.href, dataset: { app: a.name },
    title: a.up ? `Open ${a.title}` : `${a.title} is not running: Burrow cannot reach it`,
  },
  icon,
  el('span', { class: 'app-title' }, a.title,
    a.up ? (a.version ? el('span', { class: 'version' }, `v${a.version}`) : null)
      : el('span', { class: 'chip small down-chip' }, 'not running')),
  el('span', { class: 'app-desc' }, a.description || ''));
}

export async function mount(ctx) {
  const tiles = el('div', { class: 'app-tiles', id: 'app-tiles' });
  const empty = el('p', { class: 'empty', hidden: true },
    'No apps are installed yet. Each app registers itself here when its deploy/install.sh is run on the server.');
  ctx.main.append(el('div', { class: 'portal-page' }, tiles, empty));
  ctx.setTitle('Apps');

  let timer = null;
  let gone = false;
  async function load() {
    let apps;
    try {
      apps = (await api.session()).apps || [];
    } catch (e) {
      if (!tiles.children.length) empty.textContent = `The apps could not be listed: ${e.message}`;
      empty.hidden = tiles.children.length > 0;
      apps = null;
    }
    if (gone) return;
    if (apps) {
      tiles.replaceChildren(...apps.map(tile));
      empty.hidden = apps.length > 0;
    }
    // Something is down (or the portal did not answer): look again shortly.
    timer = setTimeout(load, !apps || apps.some((a) => !a.up) ? 5000 : 30000);
  }
  await load();
  return () => { gone = true; clearTimeout(timer); };
}
