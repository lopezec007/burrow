// The login page, shown by app.js instead of the portal's pages while this
// browser is not logged in. (It was Squirrel's; logging in is the portal's
// business now.)
//
// Pick who you are (the users who are not virtual) and type your password.
// A user who has no password yet chooses one here, typed twice, and is then
// logged in; a new installation with nobody to log in as makes its first
// user, who is an admin. Any password that is not empty is accepted; the
// meter under a new password only advises. Once logged in the browser goes
// on to where it was headed (`next`, with the fragment it carried), or the
// page is loaded again, which starts the portal proper.

import { api } from './api.js';
import { el, byText } from '../_ui/js/util.js';
import { burrowMark } from '../_ui/js/icons.js';
import { strengthMeter } from './password.js';

const LAST_USER = 'burrow.login.user'; // who logged in last on this browser, picked first next time

function remembered() {
  try { return Number(localStorage.getItem(LAST_USER)) || null; } catch { return null; }
}
function remember(id) {
  try { localStorage.setItem(LAST_USER, String(id)); } catch { /* private mode */ }
}

/** Show the login page for the session state `s` (api.session()); `next` is the path to go on to, or null. */
export function showLogin(s, next) {
  const main = document.getElementById('main');
  const topbar = document.getElementById('topbar');
  document.body.classList.add('login-mode');
  document.title = 'Log in · Burrow';
  // The title bar is the name alone: there is nowhere to go yet.
  topbar.replaceChildren(el('span', { class: 'brand has-icon' }, burrowMark({ size: 22 }), 'Burrow'));

  const users = [...s.users].sort((a, b) => byText(a.name, b.name) || a.id - b.id);
  const error = el('p', { class: 'login-error', id: 'login-error', role: 'alert', hidden: true });
  const fail = (msg) => { error.textContent = msg; error.hidden = !msg; };

  const password = el('input', { type: 'password', id: 'login-password', required: true, autocomplete: 'current-password' });
  const confirm = el('input', { type: 'password', id: 'login-confirm', autocomplete: 'new-password' });
  const meter = strengthMeter(password);
  const confirmRow = el('label', { class: 'login-field' }, el('span', {}, 'Type it again'), confirm);
  const submit = el('button', { type: 'submit', class: 'primary', id: 'login-submit' });
  const note = el('p', { class: 'hint login-note' });
  // For password managers, which pair a password with the user name next to it.
  const username = el('input', { type: 'text', autocomplete: 'username', hidden: true, 'aria-hidden': 'true', tabindex: '-1' });

  let picker = null; // the user <select>, or the new user's name box on a new installation
  const fields = [];
  if (s.first_user) {
    picker = el('input', { type: 'text', id: 'login-name', required: true, maxlength: '127', autocomplete: 'username' });
    fields.push(el('label', { class: 'login-field' }, el('span', {}, 'Your name'), picker));
  } else {
    const last = remembered();
    const start = users.find((u) => u.id === last) || users[0];
    picker = el('select', { id: 'login-user' }, users.map((u) => el('option', { value: String(u.id), selected: u === start }, u.name)));
    fields.push(el('label', { class: 'login-field' }, el('span', {}, 'Who are you?'), picker), username);
  }
  const current = () => (s.first_user ? null : users.find((u) => String(u.id) === picker.value));
  const choosing = () => s.first_user || !current()?.has_password;

  const passwordLabel = el('span', {}, 'Password');
  fields.push(el('label', { class: 'login-field' }, passwordLabel, password), meter, confirmRow);

  // Logging in, or choosing a first password: the form changes to suit the user picked.
  function sync() {
    fail('');
    const u = current();
    const first = choosing();
    username.value = u?.name || '';
    passwordLabel.textContent = first ? 'Choose a password' : 'Password';
    password.autocomplete = first ? 'new-password' : 'current-password';
    meter.hidden = !first;
    confirmRow.hidden = !first;
    confirm.required = first;
    submit.textContent = s.first_user ? 'Create and log in' : first ? 'Set password and log in' : 'Log in';
    note.textContent = s.first_user
      ? 'Nobody can log in yet: you are the first user, and an admin. Add everyone else, and the users that are not people (a joint owner, a business), under Users once you are in.'
      : first
        ? `${u.name} has no password yet: choose one now. Any password will do; the meter only advises.`
        : '';
    note.hidden = !note.textContent;
  }
  if (!s.first_user) picker.addEventListener('change', () => { password.value = ''; confirm.value = ''; password.dispatchEvent(new Event('input')); sync(); password.focus(); });

  const form = el('form', { class: 'login-form', id: 'login-form', novalidate: true }, fields, note, error, el('div', { class: 'login-actions' }, submit));
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    const u = current();
    if (s.first_user && !picker.value.trim()) { fail('Type your name.'); picker.focus(); return; }
    if (!password.value) { fail(choosing() ? 'Choose a password: any will do, but not none.' : 'Type your password.'); password.focus(); return; }
    if (choosing() && confirm.value !== password.value) { fail('The two passwords are not the same.'); confirm.focus(); return; }
    submit.disabled = true;
    try {
      let res;
      if (s.first_user) res = await api.firstUser(picker.value.trim(), password.value);
      else if (!u.has_password) res = await api.firstPassword(u.id, password.value);
      else res = await api.login(u.id, password.value);
      remember(res.user.id);
      if (next) location.assign(location.origin + next + location.hash); // this site, spelled out (app.js nextURL)
      else location.reload();
    } catch (err) {
      submit.disabled = false;
      fail(err.status === 401 ? 'Wrong password.' : err.message.replace(/^./, (c) => c.toUpperCase()));
      password.select();
      password.focus();
    }
  });

  const card = el('section', { class: 'login-card', 'aria-labelledby': 'login-title' },
    el('h1', { id: 'login-title' }, s.first_user ? 'Welcome to Burrow' : 'Log in'),
    users.length || s.first_user ? form : el('p', { class: 'empty' }, 'No one can log in.'));
  main.className = 'page-login';
  main.replaceChildren(card);
  sync();
  (s.first_user ? picker : password).focus();
}
