// Users (admins only): everyone who can log in, and the owners that are not
// people. They are the users of every app behind the portal, which is why
// one an app still refers to cannot be deleted.
//
// The table is the shared editable one (_ui/js/refedit.js): every field is a
// live control that saves as it changes; "New user" opens a draft row.

import { el, toast, userColor } from '../../_ui/js/util.js';
import { refTable } from '../../_ui/js/refedit.js';
import { confirmDialog, modal } from '../../_ui/js/widgets.js';
import { icon } from '../../_ui/js/icons.js';
import { updateUser } from '../../_ui/js/shell.js';
import { api } from '../api.js';

/**
 * Ask for your own password and do `send(password)` with it. Making someone
 * an admin, and resetting an admin's password, hand out the right to run
 * updates on the server, so the portal wants the password said again for
 * those (a browser left logged in is not enough), and for those only.
 *
 * The dialog stays open on a wrong password. Resolves to what `send`
 * resolved to; rejects with send's error when it is not about the password,
 * and with an error that says nothing was changed when the dialog is put away.
 */
function withPassword({ title, text, action, userName }, send) {
  return new Promise((resolve, reject) => {
    let settled = false;
    const password = el('input', { type: 'password', id: 'confirm-password', autocomplete: 'current-password' });
    const error = el('p', { class: 'login-error', role: 'alert', hidden: true });
    const m = modal({
      title, narrow: true,
      body: el('form', { class: 'login-form', onSubmit: (e) => e.preventDefault() },
        el('p', {}, text),
        // For password managers, which pair a password with the user name next to it.
        el('input', { type: 'text', autocomplete: 'username', value: userName, hidden: true, 'aria-hidden': 'true', tabindex: '-1' }),
        el('label', { class: 'login-field' }, el('span', {}, 'Your password, to confirm'), password),
        error),
      actions: [{ label: 'Cancel' }, { label: action, primary: true, onClick: submit }],
      onClose: () => { if (!settled) { settled = true; reject(new Error('nothing was changed: that needs your password')); } },
    });
    m.el.id = 'confirm-dialog';
    async function submit() {
      try {
        const result = await send(password.value);
        settled = true;
        resolve(result);
        return true;
      } catch (e) {
        // 403: no or a wrong password; 429: too many wrong ones. Anything else is the table's to report.
        if (e.status !== 403 && e.status !== 429) { settled = true; reject(e); return true; }
        error.textContent = e.message === 'wrong password' ? 'Wrong password.' : e.message.replace(/^./, (c) => c.toUpperCase());
        error.hidden = false;
        password.select();
        password.focus();
        return false;
      }
    }
    password.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); m.el.querySelector('.modal-foot .primary').click(); } });
    password.focus();
  });
}

const ADMIN_MEANS = 'An admin manages the users and the API tokens, and installs updates, which run on the server as root.';

export async function mount(ctx) {
  const me = ctx.user;
  ctx.setTitle('Users');
  let users = await api.users();
  const byId = () => new Map(users.map((u) => [u.id, u]));

  // Where the rows live, as the table wants it.
  const store = {
    rows: () => users,
    get: (_table, id) => byId().get(id),
    async save(_table, id, body) {
      const send = (extra = {}) => (id == null ? api.createUser({ ...body, ...extra }) : api.updateUser(id, { ...body, ...extra }));
      const was = id == null ? null : byId().get(id);
      // Someone becomes an admin who was not: your password, once more.
      const grants = body.is_admin === true && !was?.is_admin && !(body.is_virtual ?? was?.is_virtual);
      const name = body.name ?? was?.name ?? 'this user';
      const u = grants
        ? await withPassword({ title: `Make ${name} an admin?`, text: ADMIN_MEANS, action: 'Make admin', userName: me.name }, (password) => send({ password }))
        : await send();
      users = users.some((x) => x.id === u.id) ? users.map((x) => (x.id === u.id ? u : x)) : [...users, u];
      if (u.id === me.id) updateUser({ name: u.name, color: u.color });
      return u;
    },
    async remove(_table, id) {
      await api.deleteUser(id);
      users = users.filter((u) => u.id !== id);
    },
  };

  const resetButtons = new Map(); // user id -> its "reset password" button
  function syncReset(row) {
    const btn = resetButtons.get(row.id);
    if (!btn) return;
    const why = row.id === me.id ? 'Change your own password under Account'
      : row.is_virtual ? 'A virtual user has no password'
        : !row.has_password ? `${row.name} has not chosen a password yet` : '';
    btn.disabled = !!why;
    btn.title = why || `Reset ${row.name}’s password: they choose a new one the next time they log in`;
    btn.setAttribute('aria-label', `Reset the password of ${row.name}`);
  }
  async function reset(handle) {
    const row = handle.row;
    const text = `${row.name} is logged out everywhere and chooses a new password the next time they log in. Until they have, anyone who can reach the login page can choose it for them.`;
    let u;
    try {
      if (row.is_admin) {
        // An admin without a password is an admin for whoever comes first: your password, once more.
        u = await withPassword({ title: `Reset ${row.name}’s password?`, text: `${text} ${row.name} is an admin.`, action: 'Reset password', userName: me.name },
          (password) => api.resetPassword(row.id, password));
      } else {
        const ok = await confirmDialog({ title: `Reset ${row.name}’s password?`, text, action: 'Reset password', danger: true });
        if (!ok) return;
        u = await api.resetPassword(row.id);
      }
    } catch (e) {
      toast(e.message.replace(/^./, (c) => c.toUpperCase()), /nothing was changed/.test(e.message) ? { info: true } : {});
      return;
    }
    users = users.map((x) => (x.id === u.id ? u : x));
    handle.refresh();
    syncReset(u);
    toast(`${u.name} will choose a new password at their next login.`, { info: true });
  }

  const table = refTable({
    table: 'users', store, title: 'Users', noun: 'user', label: (row) => row.name,
    emptyText: 'No users yet.',
    deleteHint: 'Make them virtual instead: they keep what is theirs and can no longer log in.',
    columns: [
      { key: 'name', label: 'Name', kind: 'text', required: true, primary: true, maxLength: 127, width: 'minmax(180px, 2fr)' },
      {
        key: 'color', label: 'Colour', kind: 'color', auto: true, width: '110px',
        effective: (row) => userColor(row, users),
        autoTitle: 'Burrow picks a colour, the same one in every app',
        title: 'What the apps show this user in',
      },
      {
        key: 'is_virtual', label: 'Virtual', kind: 'check', width: '90px',
        title: 'An owner that is not a person (a couple’s “Joint”, a business): it cannot log in',
      },
      { key: 'is_admin', label: 'Admin', kind: 'check', width: '90px', title: 'Can manage the users, the API tokens and the updates' },
      {
        key: 'has_password', label: 'Password', kind: 'computed', width: '150px', draft: false,
        render: (row) => (row.is_virtual ? el('span', { class: 'muted' }, 'cannot log in')
          : row.has_password ? 'set' : el('span', { class: 'chip small', title: `${row.name} chooses a password the first time they log in` }, 'not chosen yet')),
      },
    ],
    actionsWidth: '76px',
    lock: (row) => {
      if (row.id === me.id) return { fields: { is_virtual: 'You cannot make yourself virtual: you would be logged out for good' }, delete: 'You cannot delete yourself', badge: false };
      if (row.is_virtual) return { fields: { is_admin: 'A virtual user cannot log in, so cannot be an admin' }, badge: false };
      return null;
    },
    actions: (handle) => {
      const btn = el('button', { class: 'reset-password', onClick: () => reset(handle) }, icon('key', { size: 14 }));
      resetButtons.set(handle.row.id, btn);
      syncReset(handle.row);
      return [btn];
    },
    onChange() {
      // A change to one row can change what another shows (an automatic colour, a lock).
      table.refresh();
      for (const u of users) syncReset(u);
    },
  });

  const add = el('button', { class: 'primary', id: 'btn-new-user', onClick: () => table.addDraft(add) }, icon('plus', { size: 14 }), 'New user');
  ctx.toolbar.append(add);
  ctx.main.append(el('div', { class: 'portal-page' },
    el('p', { class: 'hint' }, 'Everyone here can use every app. A new person chooses their password the first time they log in; until then anyone who can reach the login page can choose it for them, so have them log in soon.'),
    table.el));
}
