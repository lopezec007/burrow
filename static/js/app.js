// The portal's page: the login page while nobody is logged in on this
// browser, otherwise the launcher and, for admins, the pages that manage
// users, API tokens and updates. It is built on the same shell as every app
// behind the portal (_ui/js/shell.js), with the portal as "the app".
//
// ?next=/squirrel/ is where to go once logged in: a page of an app that sent
// the browser here because nobody was (the portal's redirect for a page, an
// app's own 401 for a call). The fragment the browser carried over
// (#/ledger?account=3) goes back with it.

import { startApp } from '../_ui/js/shell.js';
import { el, toast } from '../_ui/js/util.js';
import { BURROW_SVG, svgDataURL } from '../_ui/js/icons.js';
import { api } from './api.js';

// The tab's icon is the Burrow mark as the shared front end draws it.
document.getElementById('favicon')?.setAttribute('href', svgDataURL(BURROW_SVG));

/**
 * Where ?next= leads, when it is a path of this very site (anything else is
 * not followed: a link must not be able to send someone who has just typed
 * their password off to another site).
 *
 * The test is made on the path as the browser resolves it, not as it is
 * written: "/.//evil.example/login" and "/squirrel/..//evil.example" both
 * start with one slash and come out as "//evil.example/...", which read as
 * a link is another host.
 */
export function nextPath(search = location.search) {
  const next = new URLSearchParams(search).get('next');
  if (!next || !next.startsWith('/') || next.startsWith('//') || next.includes('\\')) return null;
  let u;
  try { u = new URL(next, location.origin); } catch { return null; }
  if (u.origin !== location.origin || u.pathname === '/' || u.pathname.startsWith('//') || u.pathname.includes('\\')) return null;
  return u.pathname + u.search;
}

/**
 * The address to go on to for a path nextPath() let through: spelled out
 * with this site's origin, so that it cannot be read as anything else.
 */
export const nextURL = (path) => location.origin + path + location.hash;

async function start() {
  const main = document.getElementById('main');
  let session;
  try {
    session = await api.session();
  } catch (e) {
    main.replaceChildren(el('p', { class: 'empty' }, `Failed to load: ${e.message}`));
    toast(`Failed to load: ${e.message}`);
    return;
  }
  const next = nextPath();
  if (!session.user) {
    const { showLogin } = await import('./login.js');
    showLogin(session, next);
    return;
  }
  // Already logged in (in another tab, say): straight on to where the link led.
  if (next) { location.replace(nextURL(next)); return; }
  if (location.search) history.replaceState(null, '', location.pathname + location.hash);
  api.loggedIn = true;

  const admin = session.user.is_admin;
  await startApp({
    name: 'burrow',
    title: 'Burrow',
    tagline: 'the way in to everything on this server',
    portal: './',
    session,
    version: () => session.burrow,
    pages: [
      { route: 'apps', label: 'Apps', load: () => import('./pages/apps.js') },
      ...(admin ? [
        { route: 'users', label: 'Users', load: () => import('./pages/users.js') },
        { route: 'tokens', label: 'API tokens', load: () => import('./pages/tokens.js') },
        { route: 'updates', label: 'Updates', load: () => import('./pages/updates.js') },
      ] : []),
      { route: 'account', label: 'Account', load: () => import('./pages/account.js'), nav: false },
    ],
    defaultRoute: 'apps',
  });
}

start();
