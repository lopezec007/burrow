// Thin fetch wrappers around the portal's own JSON API (docs/design.md,
// "The portal"). Every function returns a promise that rejects with an
// Error whose message is the server's error text (err.status has the HTTP
// status).
//
// A 401 on anything but logging in, or an install (whose password is checked
// again), means the session is over (logged out in another tab, unused too
// long): the page is loaded again, which shows the login page. (An app's pages go to the portal's login instead; the portal
// is already there.)

import { makeReq } from '../_ui/js/api.js';

let reloading = false;
const req = makeReq('Burrow', {
  portal: './',
  onUnauthorized: (path) => {
    if (path.startsWith('api/auth/') || path.endsWith('/install') || path === 'api/updates/install-all' || reloading || !api.loggedIn) return;
    reloading = true;
    location.reload();
  },
});

export const api = {
  /** Set by app.js once someone is logged in: only then does a 401 mean "the session ended". */
  loggedIn: false,

  version: () => req('GET', 'api/version'),

  // Logging in (login.js, app.js). session(): {user: {id, name, color, is_admin} | null,
  // users: [{id, name, color, has_password}], first_user, apps: [...] (logged in), burrow: {version, date, build}}
  session: () => req('GET', 'api/session'),
  login: (userId, password) => req('POST', 'api/auth/login', { user_id: userId, password }),
  /** A user without a password chooses one, and is logged in. */
  firstPassword: (userId, password) => req('POST', 'api/auth/first-password', { user_id: userId, password }),
  /** The first user of a new installation, logged in (and an admin). */
  firstUser: (name, password) => req('POST', 'api/auth/first-user', { name, password }),
  logout: () => req('POST', 'api/auth/logout'),
  changePassword: (current, next) => req('POST', 'api/auth/password', { current_password: current, new_password: next }),

  // Your phones (the Burrow app signs in on them): [{id, name, created_utc, last_seen_utc, apps: [name, ...]}].
  devices: () => req('GET', 'api/devices'),
  /** The phone, and the apps on it that came in through it, stop working at once. */
  signOutDevice: (id) => req('DELETE', `api/devices/${id}`),

  // Users: {id, name, color, is_virtual, is_admin, has_password}. What makes
  // someone an admin, or resets an admin's password, also takes `password`:
  // your own, said again (403 when it is missing or wrong).
  users: () => req('GET', 'api/users'),
  createUser: (body) => req('POST', 'api/users', body),
  updateUser: (id, body) => req('PATCH', `api/users/${id}`, body),
  deleteUser: (id) => req('DELETE', `api/users/${id}`),
  /** The user chooses a new password at their next login; they are logged out everywhere. */
  resetPassword: (id, password) => req('POST', `api/users/${id}/reset-password`, password ? { password } : undefined),

  // API tokens: {id, app, name, created_utc, last_used_utc}; createToken's answer also has `token`, this once.
  tokens: () => req('GET', 'api/tokens'),
  createToken: (app, name) => req('POST', 'api/tokens', { app, name }),
  deleteToken: (id) => req('DELETE', `api/tokens/${id}`),

  // Updates: [{name, title, running, installed, latest, update, ahead, notes, last_from, last_to, state, message, checked_utc, updated_utc}]
  updates: () => req('GET', 'api/updates'),
  checkUpdates: () => req('POST', 'api/updates/check'),
  install: (name, password) => req('POST', `api/updates/${name}/install`, { password }),
  // Update all: an install of each named component (each must have a newer release).
  installAll: (names, password) => req('POST', 'api/updates/install-all', { names, password }),
  // Release notes: {pending, last}, each null or {from, to, releases, more} (internal/portal/updates/notes.go).
  updateNotes: (name) => req('GET', `api/updates/${name}/notes`),
  /** The output of the component's last run, as text. */
  async updateLog(name) {
    const res = await fetch(`api/updates/${name}/log`);
    if (!res.ok) throw new Error(`the log could not be read (${res.status})`);
    return res.text();
  },
};
