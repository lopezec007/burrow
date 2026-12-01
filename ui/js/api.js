// The fetch wrapper behind every app's api.js.
//
//   import { makeReq, query, filesForm, NOT_MODIFIED } from '../_ui/js/api.js';
//   const req = makeReq('Squirrel');
//   export const api = {
//     version: () => req('GET', 'api/version'),
//     updateRef: (table, id, body) => req('PATCH', `api/ref/${table}/${id}`, body),
//   };
//
// Paths are relative ("api/ref", never "/api/ref"): a page is always at its
// app's root and routed by the hash, so the same path is right at / on the
// app's own port and under /squirrel/ behind the portal.
//
// req(method, path, body, extra) resolves to the parsed JSON (null for 204,
// NOT_MODIFIED for 304) and rejects with an Error whose message is the
// server's error text and whose `status` is the HTTP status.
//
//   body    a plain value (sent as JSON), a FormData (multipart) or a Blob (as it is)
//   extra   {headers} added to the request, onResponse(res) to read the response's headers
//
// A 401 means the portal's session is over (logged out elsewhere, unused too
// long): the browser is sent to the portal's login, which comes back to this
// very page afterwards.

/** What req() returns for 304 Not Modified (a conditional GET: the caller's copy is current). */
export const NOT_MODIFIED = Symbol('not modified');

/**
 * Where to log in so as to come back to the page now showing. `portal` is
 * the portal's root relative to this page: '../' for an app (the default),
 * './' for the portal itself.
 */
export function loginURL(portal = '../') {
  const u = new URL(portal, location.href);
  u.search = `?next=${encodeURIComponent(location.pathname + location.search)}`;
  u.hash = location.hash; // the portal hands it back with `next`
  return u.href;
}

let leaving = false;
/** Send the browser to the portal's login (once: every request in flight gets the same 401). */
export function goToLogin(portal = '../') {
  if (leaving) return;
  leaving = true;
  // Without a portal in front (development) this page is its own "../": do
  // not go round in circles if it answers 401 again.
  const target = loginURL(portal);
  let last = null;
  try { last = sessionStorage.getItem('burrow.login-redirect'); } catch { /* no storage */ }
  const stamp = `${target} ${Math.floor(Date.now() / 10000)}`;
  if (last === stamp) { leaving = false; return; }
  try { sessionStorage.setItem('burrow.login-redirect', stamp); } catch { /* no storage */ }
  location.assign(target);
}

/**
 * The request function for one app.
 *
 *   makeReq('Squirrel', {
 *     portal: '../',                     where the portal is (see loginURL)
 *     onUnauthorized: (path) => {},      instead of going to the login (the portal's own pages show it themselves)
 *     headers: () => ({'X-Planner-Client': id}),   headers for every request
 *   })
 */
export function makeReq(appTitle, { portal = '../', onUnauthorized = null, headers = null } = {}) {
  return async function req(method, path, body, extra = {}) {
    const opts = { method, headers: { ...(headers ? headers() : {}), ...extra.headers } };
    if (body instanceof FormData) {
      opts.body = body; // the browser sets the multipart boundary
    } else if (body instanceof Blob) {
      opts.headers['Content-Type'] = body.type || 'application/octet-stream'; // a file sent as it is
      opts.body = body;
    } else if (body !== undefined) {
      opts.headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(body);
    }
    let res;
    try {
      res = await fetch(path, opts);
    } catch (e) {
      throw new Error(`Cannot reach the ${appTitle} server`);
    }
    if (extra.onResponse) extra.onResponse(res);
    if (res.status === 204) return null;
    if (res.status === 304) return NOT_MODIFIED;
    const data = await res.json().catch(() => ({}));
    if (res.status === 401) {
      if (onUnauthorized) onUnauthorized(path); else goToLogin(portal);
    }
    if (!res.ok) {
      const err = new Error(data.error || `${method} ${path} failed (${res.status})`);
      err.status = res.status;
      throw err;
    }
    return data;
  };
}

/** {a: 1, b: '', c: null} -> "?a=1" ('' when nothing is left). */
export function query(params) {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params || {})) {
    if (v != null && v !== '') q.set(k, v);
  }
  const s = q.toString();
  return s ? `?${s}` : '';
}

/** Files as the multipart form an upload endpoint takes (each under `field`). */
export function filesForm(files, field = 'files') {
  const form = new FormData();
  for (const f of files) form.append(field, f, f.name);
  return form;
}
