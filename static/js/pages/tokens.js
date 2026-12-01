// API tokens (admins only): what another program sends instead of logging
// in. A token is for one app, good on the paths that app says take one (its
// integration API), and shown once, when it is made: only its hash is kept.

import { el, toast, fmtAgo, fmtStamp, byText } from '../../_ui/js/util.js';
import { modal, confirmDialog } from '../../_ui/js/widgets.js';
import { icon } from '../../_ui/js/icons.js';
import { api } from '../api.js';

const COLS = 'minmax(120px, 1fr) minmax(160px, 2fr) 170px 170px 60px';

export async function mount(ctx) {
  ctx.setTitle('API tokens');
  let [tokens, session] = await Promise.all([api.tokens(), api.session()]);
  const apps = (session.apps || []).filter((a) => a.takes_tokens);
  const titleOf = (name) => (session.apps || []).find((a) => a.name === name)?.title || name;

  const header = el('div', { class: 'row header', role: 'row' },
    ['App', 'Name', 'Created', 'Last used', ''].map((h) => el('div', { role: 'columnheader' }, h)));
  const note = el('div', { class: 'empty' });
  const table = el('div', { class: 'table portal-table', role: 'table', 'aria-label': 'API tokens', id: 'tokens-table' });
  table.style.setProperty('--cols', COLS);

  function draw() {
    const rows = [...tokens].sort((a, b) => byText(a.app, b.app) || byText(a.name, b.name)).map((t) =>
      el('div', { class: 'row', role: 'row', dataset: { id: t.id, name: t.name } },
        el('div', { role: 'cell' }, titleOf(t.app)),
        el('div', { role: 'cell', class: 'name' }, t.name),
        el('div', { role: 'cell', title: `${t.created_utc} (UTC)` }, fmtStamp(t.created_utc)),
        el('div', { role: 'cell', title: t.last_used_utc ? `${fmtStamp(t.last_used_utc)}` : 'Not used yet' },
          t.last_used_utc ? fmtAgo(t.last_used_utc) : el('span', { class: 'muted' }, 'never')),
        el('div', { class: 'actions', role: 'cell' },
          el('button', { class: 'danger delete', title: 'Revoke: the token stops working at once', 'aria-label': `Revoke ${t.name}`, onClick: () => revoke(t) },
            icon('trash', { size: 14 })))));
    note.textContent = apps.length
      ? 'No tokens yet.'
      : 'No tokens yet, and none of the installed apps has anything that takes one.';
    table.replaceChildren(header, ...rows, ...(rows.length ? [] : [note]));
  }

  async function revoke(t) {
    const ok = await confirmDialog({
      title: `Revoke “${t.name}”?`,
      text: `Whatever uses this token for ${titleOf(t.app)} stops working at once. It cannot be brought back; a new one would have to be made and put in its place.`,
      action: 'Revoke', danger: true,
    });
    if (!ok) return;
    try {
      await api.deleteToken(t.id);
      tokens = tokens.filter((x) => x.id !== t.id);
      draw();
    } catch (e) {
      toast(e.message.replace(/^./, (c) => c.toUpperCase()));
    }
  }

  /** The new token, this once. */
  function reveal(t) {
    const box = el('input', { type: 'text', readonly: true, id: 'new-token', value: t.token, 'aria-label': 'The new token', onFocus: () => box.select() });
    const copy = el('button', { id: 'btn-copy-token', onClick: async () => {
      try {
        await navigator.clipboard.writeText(t.token);
        copy.textContent = 'Copied';
      } catch {
        box.select(); // no clipboard access (plain http, an old browser): the text is selected to copy by hand
        copy.textContent = 'Press Ctrl+C';
      }
    } }, icon('copy', { size: 14 }), ' Copy');
    modal({
      title: `Token “${t.name}” for ${titleOf(t.app)}`,
      body: [
        el('p', {}, 'Copy it now: it is shown this once. Burrow keeps only its fingerprint and cannot show it again.'),
        el('div', { class: 'token-reveal' }, box, copy),
        el('p', { class: 'hint' }, 'The program sends it with each request:'),
        el('pre', { class: 'token-use' }, `Authorization: Bearer ${t.token}\n\n${location.origin}/${t.app}/…`),
      ],
      actions: [{ label: 'Done', primary: true }],
    });
    box.select();
  }

  function create(returnTo) {
    const app = el('select', { id: 'token-app' }, apps.map((a) => el('option', { value: a.name }, a.title)));
    const name = el('input', { type: 'text', id: 'token-name', maxlength: '63', autocomplete: 'off', placeholder: 'what will use it, e.g. magpie' });
    const error = el('p', { class: 'login-error', role: 'alert', hidden: true });
    const m = modal({
      title: 'New API token', narrow: true,
      body: el('div', { class: 'login-form' },
        el('label', { class: 'login-field' }, el('span', {}, 'For'), app),
        el('label', { class: 'login-field' }, el('span', {}, 'Name'), name),
        error),
      actions: [{ label: 'Cancel' }, { label: 'Create token', primary: true, onClick: submit }],
      onClose: () => { if (returnTo) returnTo.focus(); },
    });
    async function submit() {
      if (!name.value.trim()) { error.textContent = 'Give the token a name: what will use it.'; error.hidden = false; name.focus(); return false; }
      let t;
      try {
        t = await api.createToken(app.value, name.value.trim());
      } catch (e) {
        error.textContent = e.message.replace(/^./, (c) => c.toUpperCase());
        error.hidden = false;
        return false;
      }
      tokens = [...tokens, t];
      draw();
      // The dialog closes first (returning true), then the token is shown.
      setTimeout(() => reveal(t));
      return true;
    }
    name.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); m.el.querySelector('.modal-foot .primary').click(); } });
    name.focus();
  }

  const add = el('button', {
    class: 'primary', id: 'btn-new-token', disabled: !apps.length,
    title: apps.length ? 'Make a token for a program to use' : 'None of the installed apps has anything that takes a token',
    onClick: () => create(add),
  }, icon('plus', { size: 14 }), 'New token');
  ctx.toolbar.append(add);
  ctx.main.append(el('div', { class: 'portal-page' },
    el('p', { class: 'hint' }, 'A token lets a program (a script, another service) use one app’s integration API without logging in. Give each program its own, so that one can be revoked without the others noticing.'),
    table));
  draw();
}
