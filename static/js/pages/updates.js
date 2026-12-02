// Updates (admins only): what each component runs, the newest release the
// last check found, and the buttons that ask for a check or an install.
//
// The portal itself does neither: it leaves a request for the updater, a
// separate root service on the server, and shows what that reports. So the
// page polls, quickly while something is waiting or under way, and carries
// on through the portal being restarted by its own update.
//
// What runs is the truth (each component says it); the latest release is
// only as fresh as the last check. Install is offered only for a release
// newer than what runs (the server compares them, by version), and the page
// asks for a check by itself when it opens on one that is old.

import { el, toast, fmtAgo, fmtStamp } from '../../_ui/js/util.js';
import { modal } from '../../_ui/js/widgets.js';
import { icon } from '../../_ui/js/icons.js';
import { api } from '../api.js';

const COLS = 'minmax(130px, 1.2fr) 110px 110px minmax(220px, 3fr) 130px 190px';
const BUSY = new Set(['queued', 'checking', 'installing']);
// When the page opens, a check older than this is made again; and one older
// than a minute when what runs is newer than what it found (installed by
// hand since). Once per visit to the page, never while anything is under way.
const STALE_MS = 10 * 60 * 1000;
const AHEAD_MS = 60 * 1000;

/** What a row says about itself: {cls, text, spin, note}. */
function describe(r) {
  switch (r.state) {
    case 'queued': return { cls: 'busy', text: 'Waiting for the updater', spin: true };
    case 'checking': return { cls: 'busy', text: 'Checking', spin: true };
    case 'installing': return { cls: 'busy', text: r.latest ? `Installing ${r.latest}` : 'Installing', spin: true };
    case 'failed': return { cls: 'failed', text: 'Failed' };
  }
  if (!r.latest) return { cls: '', text: 'Not checked yet' };
  if (!r.running) return { cls: 'failed', text: 'Not running' };
  if (r.update) return { cls: 'new', text: 'Update available' };
  if (r.ahead) return { cls: '', text: 'Newer than latest', note: `${r.running} is newer than the latest known release (${r.latest}): check for updates.` };
  return { cls: 'ok', text: 'Up to date' };
}

/** Is what the page knows about this row old enough to ask the updater again? */
function stale(r) {
  if (BUSY.has(r.state)) return false;
  const age = r.checked_utc ? Date.now() - Date.parse(r.checked_utc) : Infinity;
  return !(age <= STALE_MS) || (r.ahead && age > AHEAD_MS);
}

export async function mount(ctx) {
  ctx.setTitle('Updates');
  const loadedAs = (await api.version()).version; // what this page's portal was when it loaded
  let rows = [];
  let gone = false;
  let timer = null;
  let lost = false; // the portal did not answer the last poll
  let settleUntil = 0; // keep looking often until then: something has just finished and is restarting

  const header = el('div', { class: 'row header', role: 'row' },
    ['Component', 'Running', 'Latest', 'Status', 'Checked', ''].map((h) => el('div', { role: 'columnheader' }, h)));
  const table = el('div', { class: 'table portal-table', role: 'table', 'aria-label': 'Updates', id: 'updates-table' });
  table.style.setProperty('--cols', COLS);
  const notice = el('p', { class: 'hint notice', id: 'updates-notice', hidden: true });
  const check = el('button', { class: 'primary', id: 'btn-check', onClick: checkNow }, icon('refresh', { size: 14 }), 'Check now');
  ctx.toolbar.append(check);

  function draw() {
    const anyBusy = rows.some((r) => BUSY.has(r.state));
    check.disabled = anyBusy;
    table.replaceChildren(header, ...rows.map((r) => {
      const d = describe(r);
      const busy = BUSY.has(r.state);
      // r.update: the release newer than what runs (or the latest, when nothing answers); "" when there is none.
      const canInstall = !busy && !!r.update;
      const last = r.installed && r.running && r.installed !== r.running ? ` The last install recorded is ${r.installed}.` : '';
      const message = d.note || r.message;
      return el('div', { class: 'row', role: 'row', dataset: { name: r.name, state: r.state } },
        el('div', { role: 'cell', class: 'name' }, r.title),
        el('div', { role: 'cell', class: 'mono running', title: r.running ? `What answers now.${last}` : `${r.title} is not answering` },
          r.running || el('span', { class: 'muted' }, 'down')),
        el('div', { role: 'cell', class: 'mono latest', title: 'The newest release tag the last check found' }, r.latest || el('span', { class: 'muted' }, '—')),
        el('div', { role: 'cell', class: 'state' },
          d.spin ? el('span', { class: 'spinner', 'aria-hidden': 'true' }) : null,
          el('span', { class: `chip state-chip ${d.cls}`.trim() }, d.text),
          message ? el('span', { class: 'message', title: message }, message) : null),
        el('div', { role: 'cell', title: r.checked_utc ? fmtStamp(r.checked_utc) : '' }, r.checked_utc ? fmtAgo(r.checked_utc) : el('span', { class: 'muted' }, 'never')),
        el('div', { class: 'wide-actions', role: 'cell' },
          canInstall ? el('button', {
            class: 'primary install', onClick: () => install(r),
            title: `Fetch the releases again, then check out the newest (${r.update}, unless a newer one has been tagged since), build it and run its installer on the server`,
          }, `Install ${r.update}`) : null,
          el('button', { class: 'log', onClick: () => showLog(r), title: 'The output of the last check or install' }, 'Log')));
    }));
    notice.hidden = !lost;
    if (lost) notice.textContent = 'Burrow is not answering. If it is updating itself it restarts and will be back in a moment; this page keeps trying.';
  }

  async function poll() {
    clearTimeout(timer);
    if (gone) return;
    try {
      const before = rows;
      rows = await api.updates();
      if (lost || finishedSelf(before, rows)) offerReload();
      // What was just installed is restarting: its new version shows in a moment.
      if (before.some((r) => BUSY.has(r.state)) && !rows.some((r) => BUSY.has(r.state))) settleUntil = Date.now() + 15000;
      lost = false;
    } catch (e) {
      if (e.status === 401 || e.status === 403) return; // logged out or demoted: api.js / the next page says so
      lost = true;
    }
    if (gone) return;
    draw();
    timer = setTimeout(poll, lost || Date.now() < settleUntil || rows.some((r) => BUSY.has(r.state)) ? 1500 : 20000);
  }

  // The portal that answers now is not the one this page came from: its own
  // files may have changed under the page.
  let offered = false;
  function finishedSelf(before, now) {
    const was = before.find((r) => r.name === 'burrow'), is = now.find((r) => r.name === 'burrow');
    return !!was && !!is && BUSY.has(was.state) && !BUSY.has(is.state);
  }
  function offerReload() {
    const self = rows.find((r) => r.name === 'burrow');
    if (offered || !self || self.running === `v${loadedAs}`) return;
    offered = true;
    toast(`Burrow is now ${self.running}. Reload the page to use it.`, { info: true, ms: 60000, action: { label: 'Reload', onClick: () => location.reload() } });
  }

  async function checkNow() {
    check.disabled = true;
    try {
      rows = await api.checkUpdates();
    } catch (e) {
      toast(e.message.replace(/^./, (c) => c.toUpperCase()));
    }
    draw();
    poll();
  }

  /** What the page opened on is old, or behind what runs: ask again, once. */
  async function refreshStale() {
    if (gone || lost || rows.some((r) => BUSY.has(r.state)) || !rows.some(stale)) return;
    await checkNow();
  }

  /** Installing runs the repository's install script as root on the server: the admin's password, once more. */
  function install(r) {
    const password = el('input', { type: 'password', id: 'install-password', autocomplete: 'current-password' });
    const error = el('p', { class: 'login-error', role: 'alert', hidden: true });
    const m = modal({
      title: `Install ${r.title} ${r.update}?`, narrow: true,
      body: el('form', { class: 'login-form', onSubmit: (e) => e.preventDefault() },
        el('p', {}, `${r.title} runs ${r.running || 'nothing (it is not answering)'}. The server fetches the releases again and checks out the newest, ${r.update} (or a newer one, if one has been tagged since the last check), builds it and runs its installer, as `,
          el('code', {}, 'git pull && sudo deploy/install.sh'), ' would by hand.'),
        el('p', {}, r.name === 'burrow'
          ? 'Burrow restarts: every app is unreachable for a few seconds, and nobody is logged out.'
          : `${r.title} restarts, after backing up its data if the new version changes how it is stored.`),
        el('input', { type: 'text', autocomplete: 'username', value: ctx.user.name, hidden: true, 'aria-hidden': 'true', tabindex: '-1' }),
        el('label', { class: 'login-field' }, el('span', {}, 'Your password, to confirm'), password),
        error),
      actions: [{ label: 'Cancel' }, { label: `Install ${r.update}`, primary: true, onClick: submit }],
    });
    m.el.id = 'install-dialog';
    async function submit() {
      try {
        rows = await api.install(r.name, password.value);
      } catch (e) {
        error.textContent = e.status === 401 ? 'Wrong password.' : e.message.replace(/^./, (c) => c.toUpperCase());
        error.hidden = false;
        password.select();
        password.focus();
        return false;
      }
      draw();
      poll();
      return true;
    }
    password.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); m.el.querySelector('.modal-foot .primary').click(); } });
    password.focus();
  }

  function showLog(r) {
    const pre = el('pre', { class: 'update-log', id: 'update-log', tabindex: '0' }, 'Loading…');
    let open = true;
    let logTimer = null;
    async function load() {
      if (!open) return;
      try {
        const text = await api.updateLog(r.name);
        const atEnd = pre.scrollTop + pre.clientHeight >= pre.scrollHeight - 4;
        pre.textContent = text || 'Nothing has been run for this component yet.';
        if (atEnd) pre.scrollTop = pre.scrollHeight;
      } catch (e) {
        pre.textContent = `The log could not be read: ${e.message}`;
      }
      // While it is being written, follow it.
      const now = rows.find((x) => x.name === r.name);
      if (open && now && BUSY.has(now.state)) logTimer = setTimeout(load, 1500);
    }
    modal({
      title: `${r.title}: the last run`, wide: true, body: pre,
      actions: [{ label: 'Refresh', onClick: async () => { await load(); return false; } }, { label: 'Close', primary: true }],
      onClose: () => { open = false; clearTimeout(logTimer); },
    });
    load();
  }

  ctx.main.append(el('div', { class: 'portal-page' },
    el('p', { class: 'hint' }, 'Each component is updated from its own repository, to its newest release tag. “Check now” looks for new ones (and the page looks by itself when what it knows is old). Install, offered only for a release newer than what runs, fetches the releases again, checks the newest out on the server, builds it and runs its installer: what ',
      el('code', {}, 'git pull && sudo deploy/install.sh'), ' does by hand. Nothing is installed until you say so.'),
    notice,
    table));
  await poll();
  refreshStale();
  return () => { gone = true; clearTimeout(timer); };
}
