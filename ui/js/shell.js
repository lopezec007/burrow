// The application shell every Burrow app shares: the title bar, the hash
// router with its page lifecycle, the current user and the way to the other
// apps. An app's own app.js is a call to startApp() and nothing else.
//
//   import { startApp } from '../_ui/js/shell.js';
//
//   startApp({
//     name: 'squirrel',                       the app's name in the portal's registry (/squirrel/)
//     title: 'Squirrel',
//     tagline: 'Savings, Quarterly Investments, ...',     the brand's tooltip
//     icon: () => svgNode,                    the mark beside the name (optional)
//     pages: [
//       { route: 'ledger', label: 'Ledger', load: () => import('./pages/ledger.js') },
//       { route: 'list', label: 'List', load: ..., under: 'lists' },   shown under another page in the navigation
//       { route: 'account', label: 'Account', load: ..., nav: false }, reached by links only
//       { route: 'settings', label: 'Settings', load: ..., gear: true },   the gear at the right
//     ],
//     defaultRoute: 'ledger',
//     init: async ({ user }) => {},           before the first page: load reference data, preferences
//     version: () => app,                     {version, date, build} once init is done (default: GET api/version)
//     versionTitle: (info) => 'text',         added to the version's tooltip
//     userColor: (user) => '#rrggbb',         default: util.js userColor
//     userMenu: [{label, onClick}],           the app's own entries in the user menu, above "Account…"
//     rewriteHash: (raw) => raw,              old routes: return the route to show instead ('budget-config' -> 'settings?section=budget')
//     filterKey: false,                       true: Ctrl+F goes to the toolbar's .filter-box first
//   });
//
// Routes are #/<page>?<params>. Each page is a module exporting
//
//   export async function mount(ctx)   // may return a cleanup function
//
// where ctx = {
//   main,      the element to render into (empty; laid out as <main> itself)
//   toolbar,   the title bar slot for the page's own controls (empty; laid out as the toolbar itself)
//   params,    URLSearchParams from the hash, e.g. #/ledger?account=3
//   setParams(obj, {replace = true}),  rewrite the hash's params without remounting
//   navigate(hash),                    go to another page, e.g. navigate('#/ledger?budget_item=9')
//   setTitle(text),                    the browser tab's title (default: the page's label)
//   user,                              the current user {id, name, color, is_admin}
// }
//
// Pages are given as loader functions because import() here would resolve
// against this file, not the app's.
//
// Who is using the app comes from the app itself (GET api/me: the portal told
// it). The list of apps and logging out are the portal's, one level up
// (../api/session, ../api/auth/logout). When no portal is there (development:
// the app alone on a port) the Burrow menu says so and nobody can log out.
// The portal's own page uses this shell too, with `portal: './'` and the
// session it already fetched (`session`).

import { el, toast, contrastText, userColor as defaultUserColor } from './util.js';
import { makeReq } from './api.js';
import { closePopover, closeModals, menuButton } from './widgets.js';
import { icon, burrowMark, svgDataURL } from './icons.js';

// ---------------------------------------------------------------- state (one shell per page)

let opts = null;
let me = null;          // the current user
let portal = undefined; // the portal's session {apps, burrow, ...}; null = no portal here; undefined = not known yet
let started = false;
let dom = null;         // the title bar's parts

/** The current user: {id, name, color, is_admin} (null before startApp has it). */
export const currentUser = () => me;

/** The user changed (renamed or recoloured in the portal or by the app): redraw the user menu. */
export function updateUser(patch) {
  if (!me) return;
  me = { ...me, ...patch };
  if (started) renderUser();
}

/** Go to another page: navigate('#/ledger?account=3'). */
export function navigate(hash) { location.hash = hash; }

/**
 * An address in the portal, absolute: portalURL('#/users'), portalURL('api/session').
 * (Links must not depend on where a click happens.)
 */
export const portalURL = (path = '') => new URL(path, new URL(opts ? opts.portal : '../', location.href)).href;

let portalKnown;
const portalFound = new Promise((done) => { portalKnown = done; });
/**
 * Resolves to the portal's session ({apps, burrow, ...}) once it is known, or
 * to null when there is no portal in front of the app (development). A page
 * that links into the portal shows the link only then.
 */
export const portalReady = () => portalFound;

// ---------------------------------------------------------------- the title bar

function buildTopbar() {
  let topbar = document.getElementById('topbar') || document.querySelector('header.topbar');
  if (!topbar) { topbar = el('header'); document.body.prepend(topbar); }
  topbar.id = 'topbar';
  topbar.className = 'topbar';
  let main = document.getElementById('main');
  if (!main) { main = el('main', { id: 'main' }); topbar.after(main); }
  if (!document.getElementById('toast')) document.body.append(el('div', { id: 'toast', class: 'toast', hidden: true }));

  const gearPage = opts.pages.find((p) => p.gear);
  const mark = typeof opts.icon === 'function' ? opts.icon() : opts.icon;
  dom = {
    topbar, main,
    burrow: menuButton(burrowMark({ size: 22 }), burrowMenu, {
      id: 'btn-burrow', class: 'burrow-btn', 'aria-label': 'Burrow: the other apps', title: 'Burrow: the other apps',
    }),
    brand: el('a', {
      class: `brand${mark ? ' has-icon' : ''}`, href: `#/${opts.defaultRoute}`,
      title: opts.tagline ? `${opts.title}: ${opts.tagline}` : opts.title,
    }, mark || null, opts.title),
    nav: el('nav', { class: 'nav', id: 'nav', 'aria-label': 'Pages' }),
    toolbar: el('div', { class: 'toolbar', id: 'toolbar' }),
    version: el('span', { class: 'version', id: 'app-version' }),
    gear: gearPage ? el('a', {
      class: 'icon-btn', id: 'btn-settings', href: `#/${gearPage.route}`, 'aria-label': gearPage.label, title: gearPage.label,
    }, icon('gear', { size: 18 })) : null,
    user: el('div', { class: 'user', id: 'user' }),
  };
  topbar.replaceChildren(...[dom.burrow, dom.brand, dom.nav, dom.toolbar, dom.version, dom.gear, dom.user].filter(Boolean));

  // The title bar's exact height as a CSS variable, so the body makes room
  // for it and sticky things (table header rows) sit just beneath it however
  // the toolbar wraps.
  const sync = () => document.documentElement.style.setProperty('--topbar-h', `${topbar.getBoundingClientRect().height}px`);
  new ResizeObserver(sync).observe(topbar);
  sync();
}

/** An app's icon as the portal sent it (SVG text): an <img>, so nothing in it can run. */
const appIcon = (svgText) => (svgText ? el('img', { src: svgDataURL(svgText), alt: '', width: 18, height: 18 }) : null);

/** The Burrow button's menu: home and the installed apps, the one showing marked. */
function burrowMenu() {
  if (portal === undefined) return [{ note: 'Looking for Burrow…' }];
  if (!portal) return [{ label: 'Burrow is not running here', disabled: true, title: 'This app is running on its own (development): there is no portal in front of it.' }];
  const isPortal = opts.name === 'burrow';
  const items = [{ label: 'Burrow home', href: portalURL(''), icon: burrowMark({ size: 18 }), current: isPortal, id: 'menu-burrow-home' }];
  const apps = portal.apps || [];
  if (apps.length) items.push({ separator: true });
  for (const a of apps) {
    items.push({
      label: a.title || a.name, href: a.href || portalURL(`${a.name}/`), icon: appIcon(a.icon), current: a.name === opts.name,
      hint: a.up === false ? 'not running' : null, title: a.description || null,
    });
  }
  return items;
}

function renderUser() {
  if (!me) { dom.user.replaceChildren(); return; }
  const here = !!portal;
  const btn = menuButton(el('span', { class: 'user-name' }, me.name), () => {
    const own = typeof opts.userMenu === 'function' ? opts.userMenu(me) : (opts.userMenu || []);
    const items = [...own];
    if (here) {
      if (items.length) items.push({ separator: true });
      items.push({ label: 'Account…', href: portalURL('#/account'), title: 'Your name, colour and password' });
      items.push({ label: 'Log out', onClick: logOut });
    } else if (portal === null) {
      items.push({ note: 'No portal here: this is the development user.' });
    } else {
      items.push({ note: 'Looking for Burrow…' });
    }
    return items;
  }, {
    id: 'user-menu', class: 'user-btn', align: 'right', 'aria-label': `Logged in as ${me.name}`,
    title: `Logged in as ${me.name}. To use ${opts.title} as someone else, log out.`,
  });
  const color = (opts.userColor && opts.userColor(me)) || defaultUserColor(me);
  if (color && color !== 'transparent') Object.assign(btn.style, { background: color, color: contrastText(color), borderColor: color });
  dom.user.replaceChildren(btn);
}

async function logOut() {
  try {
    const res = await fetch(portalURL('api/auth/logout'), { method: 'POST' });
    if (!res.ok && res.status !== 401) throw new Error(`the portal answered ${res.status}`);
  } catch (e) {
    toast(`Could not log out: ${e.message}`);
    return;
  }
  // The portal shows its login page. On the portal's own page that address
  // differs from this one by the hash at most, which would not load anything.
  const home = portalURL('');
  if (home === location.href.split('#')[0]) { history.replaceState(null, '', home); location.reload(); }
  else location.assign(home);
}

/** Show what is running: setVersion({version, date, build}). */
export function setVersion(info) {
  if (!dom) return;
  const v = info && info.version;
  dom.version.textContent = v ? `v${v}` : '';
  if (!v) { dom.version.title = ''; return; }
  const build = info.build && info.build !== 'dev' ? ` (build ${info.build})` : '';
  const more = opts.versionTitle ? opts.versionTitle(info) : '';
  dom.version.title = `${opts.title} ${v}${info.date ? `, released ${info.date}` : ''}${build}${more ? `. ${more}` : ''}`;
}

/** The portal's session, or null when there is no portal one level up. */
async function fetchPortal() {
  // An app at the top of its host has nobody above it: "../" is the app
  // itself (development, the app alone on a port). Asking would only put a
  // 404 in the console on every page load.
  const itself = opts.portal === './' || opts.portal === ''; // the portal's own page asks itself
  if (!itself && portalURL('') === new URL('./', location.href).href) return null;
  try {
    const res = await fetch(portalURL('api/session'), { headers: { Accept: 'application/json' } });
    if (!res.ok) return null;
    const s = await res.json();
    return s && s.burrow ? s : null; // an app alone on a port answers its own 404 here
  } catch {
    return null;
  }
}

// ---------------------------------------------------------------- the router

function parseHash() {
  let raw = location.hash.replace(/^#\/?/, '');
  if (opts.rewriteHash) {
    const to = opts.rewriteHash(raw);
    if (to != null && to !== raw) { raw = to; history.replaceState(null, '', `#/${raw}`); }
  }
  const [path, query = ''] = raw.split('?');
  const page = opts.pages.find((p) => p.route === path) || opts.pages.find((p) => p.route === opts.defaultRoute) || opts.pages[0];
  return { page, params: new URLSearchParams(query) };
}

function renderNav(current) {
  const here = current.under || current.route;
  dom.nav.replaceChildren(...opts.pages.filter((p) => !p.gear && !p.under && p.nav !== false).map((p) =>
    el('a', { href: `#/${p.route}`, 'aria-current': p.route === here ? 'page' : null }, p.label)));
  if (dom.gear) {
    if (current.gear) dom.gear.setAttribute('aria-current', 'page'); else dom.gear.removeAttribute('aria-current');
  }
  document.title = `${current.label} · ${opts.title}`;
}

let cleanup = null;
let mountSeq = 0;
let suppressHashChange = false;

async function show() {
  const { page, params } = parseHash();
  const seq = ++mountSeq;
  closePopover();
  closeModals();
  if (cleanup) { try { cleanup(); } catch (e) { console.error(e); } cleanup = null; }
  // Each visit gets slots of its own (boxes that lay their children out as
  // if they were not there), so a page still loading when the next one is
  // asked for goes on filling slots that are no longer on screen.
  const slot = () => el('div', { class: 'slot' });
  const pageMain = slot(), pageToolbar = slot();
  dom.main.replaceChildren(pageMain);
  dom.toolbar.replaceChildren(pageToolbar);
  dom.main.className = `page-${page.route}`;
  document.body.dataset.page = page.route; // for styles that depend on the page
  renderNav(page);
  window.scrollTo(0, 0);

  const ctx = {
    main: pageMain, toolbar: pageToolbar, params, user: me,
    setParams(obj, { replace = true } = {}) {
      if (seq !== mountSeq) return;
      const q = new URLSearchParams();
      for (const [k, v] of Object.entries(obj || {})) {
        if (v == null || v === '' || (Array.isArray(v) && !v.length)) continue;
        q.set(k, Array.isArray(v) ? v.join(',') : v);
      }
      const s = q.toString();
      const hash = `#/${page.route}${s ? `?${s}` : ''}`;
      if (hash === location.hash) return;
      suppressHashChange = true;
      if (replace) history.replaceState(null, '', hash); else history.pushState(null, '', hash);
      suppressHashChange = false;
    },
    navigate(hash) { if (seq === mountSeq) location.hash = hash; },
    setTitle(text) { if (seq === mountSeq) document.title = `${text} · ${opts.title}`; },
  };
  try {
    const mod = await page.load();
    if (seq !== mountSeq) return; // navigated away while loading
    const result = await mod.mount(ctx);
    if (seq !== mountSeq) { if (typeof result === 'function') result(); return; }
    cleanup = typeof result === 'function' ? result : null;
  } catch (e) {
    console.error(e);
    if (seq !== mountSeq) return;
    pageMain.replaceChildren(el('p', { class: 'empty' }, `This page failed to load: ${e.message}`));
  }
}

// ---------------------------------------------------------------- start

function fail(e) {
  dom.main.replaceChildren(el('p', { class: 'empty' }, `Failed to load: ${e.message}`));
  toast(`Failed to load: ${e.message}`);
}

/**
 * Build the title bar, find out who is here, run the app's init and show the
 * page the hash names. Resolves once the first page has been asked for (or
 * loading failed, which the page then says).
 */
export async function startApp(options) {
  opts = { portal: '../', pages: [], ...options };
  if (!opts.defaultRoute) opts.defaultRoute = (opts.pages.find((p) => !p.gear && p.nav !== false) || opts.pages[0] || {}).route;
  document.body.dataset.app = opts.name || '';
  buildTopbar();

  window.addEventListener('hashchange', () => { if (started && !suppressHashChange) show(); });
  if (opts.filterKey) {
    // Ctrl+F (Cmd+F) goes to the page's own filter box, which searches
    // everything on the page, not only what is scrolled into view. Pressed
    // again with the cursor already there, it is the browser's own Find.
    document.addEventListener('keydown', (e) => {
      if (!(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey || e.key.toLowerCase() !== 'f') return;
      const box = dom.toolbar.querySelector('.filter-box');
      if (!box || box === document.activeElement || document.querySelector('.modal-backdrop')) return;
      e.preventDefault();
      closePopover();
      box.focus();
      box.select();
    });
  }

  // Fetch the first page's code while everything else loads, not after
  // (show() asks again, from the module cache): round trips saved on a slow link.
  Promise.resolve().then(() => parseHash().page.load()).catch(() => {});

  // The portal is asked on the side: the app does not wait for it.
  if (opts.session) { portal = opts.session; portalKnown(portal); }
  else fetchPortal().then((s) => { portal = s; portalKnown(s); if (started) renderUser(); });

  const req = makeReq(opts.title, { portal: opts.portal });
  try {
    if (opts.me) me = await opts.me();
    else if (opts.session && opts.session.user) me = opts.session.user;
    else me = (await req('GET', 'api/me')).user;
  } catch (e) {
    if (e.status === 401) { dom.main.replaceChildren(el('p', { class: 'empty' }, 'Not logged in: going to the login page…')); return; }
    fail(e);
    return;
  }

  let info;
  try {
    if (opts.init) await opts.init({ user: me });
    info = typeof opts.version === 'function' ? await opts.version() : opts.version;
    if (info === undefined) info = await req('GET', 'api/version');
  } catch (e) {
    if (e.status !== 401) fail(e);
    return;
  }

  started = true;
  setVersion(info);
  renderUser();
  if (!location.hash) history.replaceState(null, '', `#/${opts.defaultRoute}`);
  await show();
}
