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
//
// Update all installs every component that has its Install button, after one
// confirmation that lists them. When what the page knows is old, it checks
// first and confirms what that found. The updater takes the portal first and
// one component per run, the others waiting (queued) meanwhile; the portal
// restarts on the way, and the page carries on. Which components this page
// asked for is kept for the tab (sessionStorage), so that a reload after the
// portal's restart still says how the whole of it went.
//
// Release notes: what an update brings, from each release's entry in the
// component's CHANGELOG.md (or, without one, its release commit's subject,
// and the page says so), as the updater read them from the latest tag. They
// are shown in both confirmations and behind the row's "What's new" before
// an install, and behind "What changed" after one, until the next. The
// server has already cut them short; they are untrusted text, put on the
// page as text only.

import { el, toast, fmtAgo, fmtStamp } from '../../_ui/js/util.js';
import { modal } from '../../_ui/js/widgets.js';
import { icon } from '../../_ui/js/icons.js';
import { api } from '../api.js';

const COLS = 'minmax(130px, 1.2fr) 110px 110px minmax(220px, 3fr) 130px 290px';
const BUSY = new Set(['queued', 'checking', 'installing']);
// When the page opens, a check older than this is made again; and one older
// than a minute when what runs is newer than what it found (installed by
// hand since). Once per visit to the page, never while anything is under way.
const STALE_MS = 10 * 60 * 1000;
const AHEAD_MS = 60 * 1000;
// What Update all asked for: {names, at}. Forgotten after a day, or once it has said how it went.
const BATCH_KEY = 'burrow.updateAll';
const BATCH_MS = 24 * 60 * 60 * 1000;

function loadBatch() {
  try {
    const b = JSON.parse(sessionStorage.getItem(BATCH_KEY));
    return b && Array.isArray(b.names) && Date.now() - b.at < BATCH_MS ? b : null;
  } catch { return null; }
}
function saveBatch(b) {
  try { if (b) sessionStorage.setItem(BATCH_KEY, JSON.stringify(b)); else sessionStorage.removeItem(BATCH_KEY); } catch { /* not kept: the rows still say it all */ }
}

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

/** "and 3 more changes": an honest count of what is not shown. */
const more = (n, what) => (n > 0 ? el('p', { class: 'notes-more' }, `and ${n} more ${what}${n === 1 ? '' : 's'}`) : null);

/**
 * Release notes (the server's summary: {from, to, releases: [{version, date,
 * source, sections: [{title, items}], more}], more}), as text, newest first.
 */
function notesView(sum) {
  return el('div', { class: 'release-notes' },
    sum.releases.map((rel) => el('section', { class: 'release', dataset: { version: rel.version, source: rel.source } },
      el('h3', {}, `v${rel.version}`, rel.date ? el('span', { class: 'muted' }, ` ${rel.date}`) : null),
      rel.source === 'commit' ? el('p', { class: 'notes-source' }, 'No changelog entry: this is the release commit’s summary.') : null,
      rel.sections.map((s) => [
        s.title ? el('h4', {}, s.title) : null,
        el('ul', {}, s.items.map((it) => el('li', {}, it))),
      ]),
      more(rel.more, 'change'))),
    more(sum.more, 'release'));
}

/** A component's release notes from the server, or null (none, or not to be had: never an error). */
async function loadNotes(name) {
  try { return await api.updateNotes(name); } catch { return null; }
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
  let batch = loadBatch(); // what Update all asked for, until it has said how it went
  let confirmAfterCheck = false; // Update all was pressed on old news: confirm once the check is done

  const header = el('div', { class: 'row header', role: 'row' },
    ['Component', 'Running', 'Latest', 'Status', 'Checked', ''].map((h) => el('div', { role: 'columnheader' }, h)));
  const table = el('div', { class: 'table portal-table', role: 'table', 'aria-label': 'Updates', id: 'updates-table' });
  table.style.setProperty('--cols', COLS);
  const notice = el('p', { class: 'hint notice', id: 'updates-notice', hidden: true });
  const progress = el('p', { class: 'hint', id: 'update-all-status', role: 'status', hidden: true });
  const check = el('button', { class: 'primary', id: 'btn-check', onClick: checkNow }, icon('refresh', { size: 14 }), 'Check now');
  const allLabel = el('span', {}, 'Update all');
  const updateAllBtn = el('button', { id: 'btn-update-all', onClick: updateAll }, icon('download', { size: 14 }), allLabel);
  ctx.toolbar.append(check, updateAllBtn);

  /** The rows Update all would install now: those with their own Install button. */
  const installable = () => rows.filter((r) => !BUSY.has(r.state) && r.update);

  function draw() {
    const anyBusy = rows.some((r) => BUSY.has(r.state));
    check.disabled = anyBusy;
    const todo = installable();
    updateAllBtn.disabled = anyBusy || !todo.length;
    // Greyed out, it says why on its face: a disabled button's title is not shown everywhere.
    allLabel.textContent = confirmAfterCheck ? 'Checking first…' : anyBusy ? 'Update all' : todo.length ? `Update all (${todo.length})` : 'Nothing to update';
    updateAllBtn.title = anyBusy ? 'Wait until what is under way has finished'
      : !todo.length ? 'Nothing to update: every component runs the latest release known (or none is known yet: check for updates)'
        : `Install the newer release of ${todo.map((r) => r.title).join(', ')}, one after the other`;
    drawProgress();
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
          // What the update brings, before; what the last one brought, after.
          r.notes && r.update ? el('button', { class: 'notes', onClick: () => showNotes(r), title: `What ${r.update} brings, from the release notes` }, 'What’s new')
            : r.last_to ? el('button', { class: 'notes', onClick: () => showNotes(r), title: `What the last update (${r.last_from || '?'} → ${r.last_to}) brought` }, 'What changed') : null,
          el('button', { class: 'log', onClick: () => showLog(r), title: 'The output of the last check or install' }, 'Log')));
    }));
    notice.hidden = !lost;
    if (lost) notice.textContent = 'Burrow is not answering. If it is updating itself it restarts and will be back in a moment; this page keeps trying.';
  }

  /** How Update all is getting on, and when it is over, how it went for each. */
  function drawProgress() {
    const mine = batch ? batch.names.map((n) => rows.find((r) => r.name === n)).filter(Boolean) : [];
    progress.hidden = !mine.length;
    if (!mine.length) return;
    const waiting = mine.filter((r) => BUSY.has(r.state));
    if (waiting.length) {
      const now = mine.find((r) => r.state === 'installing' || r.state === 'checking');
      progress.textContent = `Update all: ${mine.length - waiting.length} of ${mine.length} done`
        + (now ? `; installing ${now.title} now, the rest wait their turn.` : '; waiting for the updater.');
      return;
    }
    const failed = mine.filter((r) => r.state === 'failed');
    progress.textContent = `Update all finished: ${mine.map((r) => (r.state === 'failed' ? `${r.title} failed` : `${r.title} runs ${r.running || '(not answering)'}`)).join('; ')}.`
      + (failed.length ? ` ${failed.length === 1 ? 'Its row says' : 'Their rows say'} why; ${failed.length === 1 ? 'it runs' : 'they run'} what ran before.` : '');
    saveBatch(null); // said: the next visit starts afresh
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
      if (confirmAfterCheck && !rows.some((r) => BUSY.has(r.state))) {
        confirmAfterCheck = false;
        if (installable().length) confirmAll();
        else toast('Nothing to update: the check found no release newer than what runs.', { info: true });
      }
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

  /**
   * Installing runs the repository's install script as root on the server:
   * the admin's password, once more. send(password) asks the server and
   * returns the rows; the dialog stays open on a wrong password.
   */
  function confirmInstall({ id, passwordId, title, paras, label, send, narrow = true }) {
    const password = el('input', { type: 'password', id: passwordId, autocomplete: 'current-password' });
    const error = el('p', { class: 'login-error', role: 'alert', hidden: true });
    const m = modal({
      title, narrow,
      body: el('form', { class: 'login-form', onSubmit: (e) => e.preventDefault() },
        ...paras,
        el('input', { type: 'text', autocomplete: 'username', value: ctx.user.name, hidden: true, 'aria-hidden': 'true', tabindex: '-1' }),
        el('label', { class: 'login-field' }, el('span', {}, 'Your password, to confirm'), password),
        error),
      actions: [{ label: 'Cancel' }, { label, primary: true, onClick: submit }],
    });
    m.el.id = id;
    async function submit() {
      try {
        rows = await send(password.value);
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

  async function install(r) {
    const notes = r.notes ? (await loadNotes(r.name))?.pending : null;
    confirmInstall({
      id: 'install-dialog', passwordId: 'install-password', title: `Install ${r.title} ${r.update}?`, label: `Install ${r.update}`,
      narrow: !notes,
      paras: [
        el('p', {}, `${r.title} runs ${r.running || 'nothing (it is not answering)'}. The server fetches the releases again and checks out the newest, ${r.update} (or a newer one, if one has been tagged since the last check), builds it and runs its installer, as `,
          el('code', {}, 'git pull && sudo deploy/install.sh'), ' would by hand.'),
        notes ? el('div', { class: 'notes-box' }, el('p', { class: 'notes-lead' }, 'What’s new'), notesView(notes)) : null,
        el('p', {}, r.name === 'burrow'
          ? 'Burrow restarts: every app is unreachable for a few seconds, and nobody is logged out.'
          : `${r.title} restarts, after backing up its data if the new version changes how it is stored.`),
      ],
      send: (password) => api.install(r.name, password),
    });
  }

  /** Update all: on old news, check first (and confirm what that found); else confirm now. */
  function updateAll() {
    if (rows.some(stale)) {
      confirmAfterCheck = true;
      checkNow();
      return;
    }
    confirmAll();
  }

  /**
   * One confirmation for all of them: each component, from what it runs to
   * what it gets, its release notes folded under it.
   */
  async function confirmAll() {
    const todo = installable();
    if (!todo.length) return;
    const self = todo.find((r) => r.name === 'burrow');
    const notes = await Promise.all(todo.map(async (r) => (r.notes ? (await loadNotes(r.name))?.pending : null)));
    const count = (s) => s.releases.length + s.more;
    confirmInstall({
      id: 'update-all-dialog', passwordId: 'update-all-password',
      title: todo.length === 1 ? `Update ${todo[0].title}?` : `Update ${todo.length} components?`,
      label: todo.length === 1 ? `Install ${todo[0].update}` : `Install ${todo.length} updates`,
      narrow: !notes.some(Boolean),
      paras: [
        el('ul', { class: 'update-all-list', id: 'update-all-list' }, todo.map((r, i) => el('li', { dataset: { name: r.name } },
          el('strong', {}, r.title), ' ', el('span', { class: 'mono' }, r.running || 'not running'), ' → ', el('span', { class: 'mono' }, r.update),
          notes[i] ? el('details', { class: 'notes-fold' },
            el('summary', {}, 'What’s new', el('span', { class: 'muted' }, ` (${count(notes[i])} release${count(notes[i]) === 1 ? '' : 's'})`)),
            notesView(notes[i])) : null))),
        el('p', {}, `One after the other${self && todo.length > 1 ? ', Burrow first' : ''}, each as `,
          el('code', {}, 'git pull && sudo deploy/install.sh'), ' would by hand, to the release above or a newer one tagged since. ',
          [
            self ? 'Burrow restarts on the way (apps unreachable for a few seconds; this page carries on). ' : '',
            todo.some((r) => r.name !== 'burrow') ? 'An app backs up its data first if its storage changes. ' : '',
            todo.length > 1 ? 'One failing does not stop the others, and runs what it ran before.' : '',
          ].join('').trim()),
      ],
      send: async (password) => {
        const names = todo.map((r) => r.name);
        const got = await api.installAll(names, password);
        batch = { names, at: Date.now() };
        saveBatch(batch);
        return got;
      },
    });
  }

  /** What's new (the update not installed yet) and what changed (the last update), as far as either is known. */
  async function showNotes(r) {
    const got = await loadNotes(r.name);
    const pending = r.update ? got?.pending : null, last = got?.last;
    const parts = [];
    if (pending) parts.push(el('div', { class: 'notes-box', id: 'notes-pending' },
      el('p', { class: 'notes-lead' }, `What ${r.update} brings, over ${r.running || 'what ran last'}`), notesView(pending)));
    if (last) parts.push(el('div', { class: 'notes-box', id: 'notes-last' },
      el('p', { class: 'notes-lead' }, last.from ? `The last update, ${last.from} → ${last.to}` : `The last update, to ${last.to}`), notesView(last)));
    modal({
      title: pending ? `${r.title}: what’s new` : `${r.title}: what changed`,
      body: parts.length ? parts : el('p', {}, 'There are no release notes for this.'),
      actions: [{ label: 'Close', primary: true }],
    }).el.id = 'notes-dialog';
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
      el('code', {}, 'git pull && sudo deploy/install.sh'), ' does by hand. “Update all” does that for every component that has an Install button, Burrow first. Nothing is installed until you say so.'),
    notice,
    progress,
    table));
  await poll();
  refreshStale();
  return () => { gone = true; clearTimeout(timer); };
}
