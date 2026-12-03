// Account: your own name and colour (which every app shows you by), your
// password, and the phones you are signed in on (the Burrow app for Android
// signs in once, and lets the other apps on the phone in as you). Reached
// from the user menu of every app's title bar.

import { el, toast, contrastText, userColor, fmtAgo, fmtStamp, PALETTE } from '../../_ui/js/util.js';
import { confirmDialog } from '../../_ui/js/widgets.js';
import { updateUser } from '../../_ui/js/shell.js';
import { api } from '../api.js';
import { strengthMeter } from '../password.js';

export async function mount(ctx) {
  let me = { ...ctx.user };
  ctx.setTitle('Account');
  let [devices, session] = await Promise.all([api.devices(), api.session()]);
  const titleOf = (name) => (session.apps || []).find((a) => a.name === name)?.title || name;

  // ---- name and colour: saved as they change, like every other field here
  const chip = el('span', { class: 'user-chip', id: 'account-chip' });
  const name = el('input', { type: 'text', id: 'account-name', maxlength: '127', autocomplete: 'off', value: me.name });
  const custom = el('input', { type: 'color', id: 'account-color', 'aria-label': 'Another colour', title: 'Another colour' });
  const auto = el('button', { id: 'account-color-auto', title: 'The colour Burrow picks for you' }, 'Automatic');
  const swatches = PALETTE.map((c) => el('button', {
    class: 'swatch', style: { background: c }, title: c, 'aria-label': `Colour ${c}`, dataset: { color: c }, onClick: () => save({ color: c }),
  }));

  function draw() {
    const color = userColor(me);
    chip.textContent = me.name;
    Object.assign(chip.style, { background: color, color: contrastText(color) });
    if (document.activeElement !== name) name.value = me.name;
    custom.value = color;
    for (const s of swatches) s.setAttribute('aria-pressed', String(s.dataset.color === me.color));
    auto.setAttribute('aria-pressed', String(!me.color));
  }
  async function save(body) {
    try {
      const u = await api.updateUser(me.id, body);
      me = { ...me, name: u.name, color: u.color };
      updateUser({ name: u.name, color: u.color }); // the title bar follows
    } catch (e) {
      toast(e.message.replace(/^./, (c) => c.toUpperCase()));
    }
    draw();
  }
  name.addEventListener('change', () => {
    const v = name.value.trim();
    if (!v) { name.value = me.name; return; }
    if (v !== me.name) save({ name: v });
  });
  name.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') name.blur();
    if (e.key === 'Escape') { name.value = me.name; name.blur(); }
  });
  custom.addEventListener('change', () => save({ color: custom.value.toLowerCase() }));
  auto.addEventListener('click', () => save({ color: null }));

  const details = el('section', { class: 'section' },
    el('h2', {}, 'You'),
    el('div', { class: 'account-form' },
      el('label', { class: 'login-field' }, el('span', {}, 'Name'), name),
      el('div', { class: 'login-field' }, el('span', {}, 'Colour'),
        el('div', { class: 'color-row' }, swatches, custom, auto)),
      el('div', { class: 'login-field' }, el('span', {}, 'How the apps show you'), el('div', {}, chip)),
      el('p', { class: 'hint' }, me.is_admin
        ? 'You are an admin: you can manage the users, the API tokens and the updates.'
        : 'Your name and colour are yours to change; an admin manages everything else about the users.')));

  // ---- the password
  const current = el('input', { type: 'password', id: 'pw-current', autocomplete: 'current-password' });
  const next = el('input', { type: 'password', id: 'pw-new', autocomplete: 'new-password' });
  const again = el('input', { type: 'password', id: 'pw-confirm', autocomplete: 'new-password' });
  const error = el('p', { class: 'login-error', id: 'pw-error', role: 'alert', hidden: true });
  const submit = el('button', { type: 'submit', class: 'primary', id: 'pw-submit' }, 'Change password');
  const fail = (msg, box) => { error.textContent = msg; error.hidden = !msg; if (box) box.focus(); };
  const form = el('form', { class: 'login-form', id: 'password-form', novalidate: true },
    // For password managers, which pair a password with the user name next to it.
    el('input', { type: 'text', autocomplete: 'username', value: me.name, hidden: true, 'aria-hidden': 'true', tabindex: '-1' }),
    el('label', { class: 'login-field' }, el('span', {}, 'Current password'), current),
    el('label', { class: 'login-field' }, el('span', {}, 'New password'), next),
    strengthMeter(next),
    el('label', { class: 'login-field' }, el('span', {}, 'Type it again'), again),
    el('p', { class: 'hint login-note' }, 'Any password will do; the meter only advises. You stay logged in here, and every other browser where you are logged in is logged out, and so are your phones.'),
    error,
    el('div', { class: 'login-actions' }, submit));
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    fail('');
    if (!next.value) return fail('Choose a new password: any will do, but not none.', next);
    if (again.value !== next.value) return fail('The two new passwords are not the same.', again);
    submit.disabled = true;
    try {
      await api.changePassword(current.value, next.value);
    } catch (err) {
      submit.disabled = false;
      return fail(err.message.replace(/^./, (c) => c.toUpperCase()), /current/.test(err.message) ? current : next);
    }
    submit.disabled = false;
    form.reset();
    next.dispatchEvent(new Event('input'));
    toast('Password changed.', { info: true });
  });
  const password = el('section', { class: 'section' }, el('h2', {}, 'Password'), form);

  // ---- the phones: where the Burrow app is signed in as you
  const deviceList = el('ul', { class: 'device-list', id: 'device-list', 'aria-label': 'Your phones' });
  function drawDevices() {
    if (!devices.length) {
      deviceList.replaceChildren(el('li', { class: 'empty' }, 'You are not signed in on any phone.'));
      return;
    }
    deviceList.replaceChildren(...devices.map((d) => el('li', { class: 'device', dataset: { id: d.id, name: d.name } },
      el('div', { class: 'device-name' }, d.name),
      el('div', { class: 'device-when muted', title: `Signed in ${fmtStamp(d.created_utc)}, last used ${fmtStamp(d.last_seen_utc)}` },
        `Signed in ${fmtStamp(d.created_utc, { date: true })} · last used ${fmtAgo(d.last_seen_utc)}`),
      el('div', { class: 'device-apps' }, d.apps.length
        ? d.apps.map((a) => el('span', { class: 'chip small' }, titleOf(a)))
        : el('span', { class: 'muted' }, 'No app uses it yet')),
      el('button', { class: 'danger device-sign-out', 'aria-label': `Sign out ${d.name}`, onClick: () => signOut(d) }, 'Sign out'))));
  }
  async function signOut(d) {
    const apps = d.apps.map(titleOf);
    const ok = await confirmDialog({
      title: `Sign out “${d.name}”?`,
      text: `The Burrow app on that phone${apps.length ? `, and ${apps.join(', ')} with it,` : ''} stops working at once, until you sign in on it again with your password.`,
      action: 'Sign out', danger: true,
    });
    if (!ok) return;
    try {
      await api.signOutDevice(d.id);
    } catch (e) {
      if (e.status !== 404) return toast(e.message.replace(/^./, (c) => c.toUpperCase())); // 404: gone already
    }
    devices = devices.filter((x) => x.id !== d.id);
    drawDevices();
  }
  const phones = el('section', { class: 'section', id: 'devices' },
    el('h2', {}, 'Phones'),
    el('p', { class: 'hint' }, 'The Burrow app for Android signs in here once, with your password, and lets the other apps on the phone (Planner’s, say) in as you. A phone that has not been used for 60 days is signed out by itself.'),
    deviceList);

  ctx.main.append(el('div', { class: 'portal-page' }, el('h1', {}, 'Account'), el('div', { class: 'account-grid' }, details, password, phones)));
  draw();
  drawDevices();
}
