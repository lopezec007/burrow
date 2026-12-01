// Editable reference tables: the data-driven component behind an app's
// Settings-like pages (and the portal's Users). A table is described by a
// list of columns; every field of an existing row is a live control that
// saves when it changes (no edit mode, no Save button), and a new row is a
// draft with an accent bar that is created with Save / Enter or dropped with
// Cancel / Escape.
//
// Three layers, each usable on its own:
//
//   refTable(config)          a whole framed table for one reference table:
//                             header, sorted rows, filter, retired rows, draft
//   liveRow(spec, row, hooks) one existing row  (for a table an app lays out
//   draftRow(spec, hooks)     one unsaved row    itself, e.g. a hierarchy)
//   makeEditor(col, ctx)      one cell's control
//
// Where the rows live is the app's business: it hands over a store once,
//
//   configureRefTables({store, fmtTime, fmtDate});
//
// store = {rows(table) -> array, get(table, id) -> row, save(table, id | null, body) -> Promise<row>,
// remove(table, id) -> Promise}: refdata.js makes one over an app's /api/ref.
// fmtTime / fmtDate show an RFC 3339 time (default: ISO order in the
// browser's zone). A spec may carry a `store` of its own instead.
//
// A spec says which table the rows belong to and what its columns are:
//
//   {
//     table: 'accounts',                  the store's name for the table
//     noun: 'account',                    used in prompts ("Delete account …?")
//     label: (row) => row.description,    what a row is called
//     columns: [...],                     see below
//     retirable: true,                    adds Retire / Restore (PATCH {retired}; rows carry retired_utc)
//     lock: (row) => ({fields: {name: 'why'}, delete: 'why', badge: 'built in'}) | null,
//                                         fields that cannot be edited / a row that cannot be deleted
//     deleteHint: 'Retire it instead.',   appended when a delete is refused (409)
//     actions: (handle) => [button...],   extra row buttons, before Retire / Delete (handle.row is the row)
//     noDelete: true,                     rows cannot be deleted here at all
//     rowClass: 'level-item',             extra class on each row
//     validate: (values) => {key, error} | null
//                                         a rule that spans columns: a draft is not saved, and a change to a
//                                         saved row is refused, while it fails; a saved row that already
//                                         fails it has the offending cell marked
//   }
//
// A column:
//
//   {
//     key: 'current_value',     the row's field (and the key sent to the API)
//     label: 'Current value',   header text; also names the control for assistive tech
//     kind: 'text' | 'int' | 'check' | 'select' | 'color' | 'url' | 'key'   (editable)
//         | 'time' | 'computed'                                             (read-only)
//         | a kind the app added with registerKind (Squirrel's 'money')
//     width: '110px',           grid track (default by kind)
//     required: true,           must be filled in
//     maxLength, placeholder, title (header tooltip), cls (extra cell class), inputTitle (the control's tooltip)
//     primary: true,            the row's name: struck through when the row is retired
//     mono, upper               text: monospace / stored upper case
//     options: 'users' | () => [{value, label}] | [...]   select: a table of the store (sorted by label) or a list
//     optionLabel: (row) => text                    select from a table: default row.name
//     create: {noun: 'category'}                    select from a table: adds a "New category…" choice
//     noneLabel, noOptions                          select: the text for "none" / for an empty list
//     dot: (value) => cssColour                     select: a colour dot before the control
//     auto: true                                    color: null is allowed and means "automatic"
//     effective: (row) => cssColour                 color: what shows while the value is null
//     autoTitle: 'text'                             color: what "Automatic" means here (its button's tooltip)
//     empty: ''                 what an emptied optional field is saved as (default null)
//     default: value | () => value                  the value a draft row starts with
//     carry: true               a run of new rows (keepAdding) starts each with the last one's value
//     dateOnly: true            time: show only the date (the tooltip has the rest)
//     neverTitle: 'text'        time: the tooltip of an empty one
//     render: (row) => node | text                  computed: the cell's content
//     searchText: (row) => text                     what the filter box matches for this cell
//     lead: (row) => node       something before the control (a caret, say)
//     span: 3                   grid columns the cell covers
//     draft: false              leave the cell empty in a draft row
//     editor: (col, ctx) => editor                  a custom control (see makeEditor)
//   }
//
// A failed save restores the control and shows the server's message in a toast.

import { el, toast, fmtAgo, fmtNum, fmtStamp, byText, fold, sentence, PALETTE } from './util.js';
import { popover, promptText } from './widgets.js';
import { icon } from './icons.js';

export { PALETTE };

// ---------------------------------------------------------------- configuration

const settings = {
  store: null,
  fmtTime: (v) => fmtStamp(v),
  fmtDate: (v) => fmtStamp(v, { date: true }),
};

/** Say where the rows live and how times are written (see the top of this file). Call once, before any table is built. */
export function configureRefTables({ store, fmtTime, fmtDate } = {}) {
  if (store) settings.store = store;
  if (fmtTime) settings.fmtTime = fmtTime;
  if (fmtDate) settings.fmtDate = fmtDate;
}

function storeOf(spec) {
  const st = (spec && spec.store) || settings.store;
  if (!st) throw new Error('refedit: no store (call configureRefTables({store}) or give the spec one)');
  return st;
}

// ---------------------------------------------------------------- helpers

const same = (a, b) => (a ?? null) === (b ?? null);
const resolve = (v) => (typeof v === 'function' ? v() : v);

/** A column's options as [{value, label}] (a table's rows sorted by label, or the column's own list). */
export function optionsOf(col, store = settings.store) {
  if (typeof col.options === 'function') return col.options();
  if (Array.isArray(col.options)) return col.options;
  const label = col.optionLabel || ((r) => r.name);
  return store.rows(col.options).map((r) => ({ value: r.id, label: label(r) })).sort((a, b) => byText(a.label, b.label));
}

const kindOf = (col) => KINDS[col.kind] || KINDS.text;
const isReadOnly = (col) => !!kindOf(col).readOnly && !col.editor;

/** What a cell shows, as plain text (for the filter box). */
function cellText(col, row, store) {
  const v = row[col.key];
  if (col.searchText) return col.searchText(row);
  if (v == null || isReadOnly(col) || col.kind === 'check') return '';
  if (col.kind === 'select') return optionsOf(col, store).find((o) => o.value === v)?.label ?? '';
  return String(v);
}

/** Everything searchable in a row, folded for matching. */
export const rowText = (spec, row) => { const st = (spec.store || settings.store); return fold(spec.columns.map((c) => cellText(c, row, st)).join(' ')); };

function cellClass(col, editable) {
  const align = kindOf(col).align;
  return [align || '', col.mono ? 'mono' : '', col.primary ? 'name' : '', editable ? 'ed' : '', col.cls || ''].filter(Boolean).join(' ');
}

/** A header cell only takes its column's alignment. */
const headerClass = (col) => (/\bnum\b/.test(col.cls || '') ? 'num' : kindOf(col).align || null);

/** The --cols grid template for a list of columns plus the actions column. */
export function gridTemplate(columns, actionsWidth = '68px') {
  return [...columns.map((c) => c.width || kindOf(c).width || KINDS.text.width), actionsWidth].join(' ');
}

/** The header row for a list of columns (the last cell heads the actions column). */
export function headerRow(columns) {
  return el('div', { class: 'row header', role: 'row' },
    columns.map((c) => el('div', { class: headerClass(c), role: 'columnheader', title: c.title, dataset: { col: c.key } }, c.label)),
    el('div', { class: 'actions', role: 'columnheader', 'aria-label': 'Actions' }));
}

function iconButton(name, attrs) {
  return el('button', attrs, icon(name, { size: 14 }));
}

function flash(cell) {
  if (!cell) return;
  cell.classList.remove('saved');
  void cell.offsetWidth; // restart the animation
  cell.classList.add('saved');
}

// ---------------------------------------------------------------- editors
//
// makeEditor(col, ctx) -> {
//   nodes,            what goes in the cell
//   control,          the focusable element (null for read-only kinds)
//   show(value, row)  display a saved value: called on every redraw of the row (so options and
//                     derived content follow the store too), and to revert a failed edit
//   read()            -> {value} or {error: 'Name is required.'}
//   mark(bad)         paint the control as invalid (draft rows)
//   focus()
//   relabel(label)    optional: name the control(s) for assistive tech (default: aria-label on `control`)
// }
// ctx = {draft, label, row(), commit(force), store}: in a live row the editor
// calls ctx.commit() when the person changes it; in a draft row nothing is
// saved until the row's Save, which read()s every editor.

/**
 * A one-line text box that reads and shows a value through parse and format:
 * the base of the text, int, url and key editors, and of an app's own kinds.
 *
 *   inputEditor(col, ctx, {
 *     parse: (text) => ({value}) | ({error}),   text is trimmed and not empty
 *     format: (value) => text,
 *     cls: 'num', attrs: {inputmode: 'decimal'},
 *   })
 *
 * col.resave: Enter saves even an unchanged value (to re-stamp a "checked" time).
 */
export function inputEditor(col, ctx, { parse, format, cls = '', attrs = {} }) {
  let shown = '';
  const input = el('input', {
    type: 'text', class: `cell-input ${cls}`.trim(), 'aria-label': ctx.label, autocomplete: 'off', spellcheck: 'false',
    placeholder: col.placeholder ?? (ctx.draft ? col.label : null), maxlength: col.maxLength, title: col.inputTitle, ...attrs,
  });
  if (ctx.draft) {
    input.addEventListener('input', () => input.classList.remove('invalid'));
  } else {
    input.addEventListener('change', () => ctx.commit());
    input.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') {
        e.preventDefault();
        if (col.resave && input.value === shown) ctx.commit(true); else input.blur();
      } else if (e.key === 'Escape') {
        input.value = shown;
        input.blur();
      }
    });
  }
  return {
    nodes: [input],
    control: input,
    show(v) { shown = format(v); input.value = shown; input.classList.remove('invalid'); },
    read() {
      const text = input.value.trim();
      if (!text) return col.required ? { error: `${col.label} is required.` } : { value: col.empty !== undefined ? col.empty : null };
      return parse(text);
    },
    mark(bad) { input.classList.toggle('invalid', bad); },
    focus() { input.focus(); },
  };
}

function textEditor(col, ctx) {
  return inputEditor(col, ctx, {
    parse: (text) => ({ value: col.upper ? text.toUpperCase() : text }),
    format: (v) => v ?? '',
    cls: [col.upper ? 'upper' : '', col.inputCls || ''].join(' ').trim(),
  });
}

function intEditor(col, ctx) {
  return inputEditor(col, ctx, {
    parse(text) {
      const s = text.replace(/,/g, '');
      if (!/^[+-]?\d+$/.test(s)) return { error: `${col.label} must be a whole number.` };
      return { value: Number(s) };
    },
    format: (v) => fmtNum(v, 0),
    cls: 'num',
    attrs: { inputmode: 'numeric' },
  });
}

/** A shortcut: one character, shown as a key cap. Typing replaces what is there. */
function keyEditor(col, ctx) {
  const base = textEditor({ ...col, maxLength: 1, inputCls: 'key-input', placeholder: ctx.draft ? 'key' : '' }, ctx);
  base.control.addEventListener('focus', () => base.control.select());
  const read = base.read;
  base.read = () => {
    const r = read();
    if (r.error || r.value == null || r.value === '') return r;
    if (/\s/.test(r.value)) return { error: `${col.label} must be a visible character.` };
    return { value: r.value.toLowerCase() };
  };
  return base;
}

/** Free text that may be a link: an open-in-new-tab icon appears beside it when it looks like a URL. */
function urlEditor(col, ctx) {
  const base = textEditor(col, ctx);
  const link = el('a', { class: 'open-link', target: '_blank', rel: 'noopener noreferrer', hidden: true }, icon('link', { size: 14 }));
  const sync = () => {
    const href = asURL(base.control.value);
    link.hidden = !href;
    if (href) { link.href = href; link.title = `Open ${href} in a new tab`; link.setAttribute('aria-label', link.title); }
  };
  base.control.addEventListener('input', sync);
  return { ...base, nodes: [base.control, link], show(v) { base.show(v); sync(); } };
}

/** The address to open for a piece of text, or null when it is not a link (only http and https are followed). */
export function asURL(text) {
  const s = String(text ?? '').trim();
  if (!s || /\s/.test(s)) return null;
  if (/^https?:\/\/[^/]+/i.test(s)) return s;
  if (/^(www\.)?[a-z0-9-]+(\.[a-z0-9-]+)*\.[a-z]{2,}(:\d+)?(\/.*)?$/i.test(s)) return `https://${s}`;
  return null;
}

function checkEditor(col, ctx) {
  const box = el('input', { type: 'checkbox', 'aria-label': ctx.label, title: col.title });
  if (!ctx.draft) box.addEventListener('change', () => ctx.commit());
  return {
    nodes: [box],
    control: box,
    show(v) { box.checked = !!v; },
    read: () => ({ value: box.checked }),
    mark() {},
    focus() { box.focus(); },
  };
}

const NEW_OPTION = '\u0000new';

function selectEditor(col, ctx) {
  let current = null;
  const sel = el('select', { class: 'cell-select', 'aria-label': ctx.label });
  const dot = col.dot ? el('span', { class: 'dot' }) : null;
  const options = () => optionsOf(col, ctx.store);
  const picked = () => options().find((o) => String(o.value) === sel.value)?.value ?? null;
  function paint(v) {
    if (dot) dot.style.background = v == null ? 'transparent' : col.dot(v);
    sel.classList.toggle('placeholder', sel.value === '');
  }
  function fill() {
    const opts = options();
    const kids = [];
    if (!col.required) kids.push(el('option', { value: '' }, col.noneLabel ?? '—'));
    else if (current == null) kids.push(el('option', { value: '' }, opts.length || col.create ? `${col.label}…` : (col.noOptions || 'Nothing to pick yet')));
    for (const o of opts) kids.push(el('option', { value: String(o.value) }, o.label));
    if (col.create) kids.push(el('option', { value: NEW_OPTION }, `New ${col.create.noun}…`));
    sel.replaceChildren(...kids);
    sel.value = current == null ? '' : String(current);
    paint(current);
  }
  sel.addEventListener('change', async () => {
    sel.classList.remove('invalid');
    if (sel.value === NEW_OPTION) {
      // Make a row in the other table on the spot, then pick it.
      sel.value = current == null ? '' : String(current);
      const name = await promptText({ title: `New ${col.create.noun}`, label: 'Name', action: 'Create' });
      if (!name) { sel.focus(); return; }
      let row;
      try {
        row = await ctx.store.save(col.options, null, { name });
      } catch (e) {
        toast(sentence(e.message));
        return;
      }
      fill();
      sel.value = String(row.id);
    }
    paint(picked());
    if (ctx.draft) current = picked(); else ctx.commit();
  });
  return {
    nodes: [dot, sel],
    control: sel,
    show(v) { current = v ?? null; fill(); sel.classList.remove('invalid'); },
    read() {
      const v = picked();
      return v == null && col.required ? { error: `${col.label} is required.` } : { value: v };
    },
    mark(bad) { sel.classList.toggle('invalid', bad); },
    focus() { sel.focus(); },
  };
}

/**
 * A colour swatch that opens a palette (and a "Custom…" picker for any
 * colour). With col.auto, null is a value too: "automatic", and col.effective
 * says what that looks like.
 */
function colorEditor(col, ctx) {
  let value = null;
  const swatch = el('button', { class: 'swatch', 'aria-label': ctx.label, 'aria-haspopup': 'dialog' });
  const text = el('span', { class: 'swatch-label' });
  function paint() {
    const row = ctx.row();
    const shown = value || (row && col.effective ? col.effective(row) : null);
    swatch.style.background = shown || 'transparent';
    swatch.classList.toggle('none', !shown);
    swatch.dataset.color = value || '';
    swatch.title = value ? `Colour ${value}: click to change it` : col.auto ? 'Automatic colour: click to choose one' : 'Click to choose a colour';
    text.textContent = value || (col.auto ? 'automatic' : '');
    text.classList.toggle('auto', !value);
  }
  function choose(c) {
    value = c;
    paint();
    if (!ctx.draft) ctx.commit();
  }
  swatch.addEventListener('click', () => {
    const custom = el('input', { type: 'color', class: 'swatch-custom-input', tabindex: '-1', 'aria-label': 'Custom colour', value: value || '#888888' });
    custom.addEventListener('change', () => { close(); choose(custom.value.toLowerCase()); });
    const panel = el('div', { class: 'swatch-pop', role: 'dialog', 'aria-label': ctx.label },
      el('div', { class: 'swatch-grid' }, PALETTE.map((c) => el('button', {
        class: 'swatch-opt', style: { background: c }, title: c, 'aria-label': c,
        'aria-pressed': value === c ? 'true' : 'false', onClick: () => { close(); choose(c); },
      }))),
      el('div', { class: 'swatch-actions' },
        el('button', { title: 'Any colour', onClick: () => custom.click() }, 'Custom…'),
        col.auto ? el('button', { disabled: value == null, title: col.autoTitle || 'No colour of its own: one is assigned by position', onClick: () => { close(); choose(null); } }, 'Automatic') : null,
        custom));
    const close = popover(swatch, panel);
    (panel.querySelector('[aria-pressed="true"]') || panel.querySelector('.swatch-opt')).focus();
  });
  return {
    nodes: [swatch, text],
    control: swatch,
    show(v) { value = v ?? null; paint(); },
    read: () => (value == null && col.required ? { error: `${col.label} is required.` } : { value }),
    mark() {},
    focus() { swatch.focus(); },
  };
}

/** A read-only RFC 3339 time, written as configureRefTables says; the tooltip says how long ago. */
function timeEditor(col, ctx) {
  const span = el('span', { class: 'ts' });
  return {
    nodes: [span],
    control: null,
    show(v) {
      const full = settings.fmtTime(v);
      span.textContent = v ? (col.dateOnly ? settings.fmtDate(v) : full) : (ctx.draft ? '' : '—');
      span.title = v ? `${full} (${fmtAgo(v)})` : (ctx.draft ? '' : (col.neverTitle || 'Never'));
      span.classList.toggle('muted', !v);
    },
  };
}

function computedEditor(col) {
  const holder = el('span', { class: 'computed' });
  return {
    nodes: [holder],
    control: null,
    show(_value, row) { const out = row ? col.render(row) : null; holder.replaceChildren(...(out == null ? [] : [out])); },
  };
}

// What a kind of column is: its control, its default grid track, how its
// cells align ('num' | 'center') and whether it only shows.
const KINDS = {
  text: { editor: textEditor, width: 'minmax(150px, 1fr)' },
  url: { editor: urlEditor, width: 'minmax(150px, 1fr)' },
  int: { editor: intEditor, width: '84px', align: 'num' },
  check: { editor: checkEditor, width: '96px', align: 'center' },
  select: { editor: selectEditor, width: '150px' },
  color: { editor: colorEditor, width: '170px' },
  key: { editor: keyEditor, width: '96px', align: 'center' },
  time: { editor: timeEditor, width: '128px', readOnly: true },
  computed: { editor: computedEditor, width: '110px', readOnly: true },
};

/**
 * Add a kind of column of the app's own (or replace a built-in one):
 *
 *   registerKind('money', {editor: (col, ctx) => inputEditor(col, ctx, {...}), width: '112px', align: 'num'});
 */
export function registerKind(name, { editor, width = KINDS.text.width, align = null, readOnly = false }) {
  KINDS[name] = { editor, width, align, readOnly };
}

/** The control for one cell (see the editor protocol above). */
export function makeEditor(col, ctx) {
  return (col.editor || kindOf(col).editor)(col, ctx);
}

// ---------------------------------------------------------------- an existing row

/**
 * One saved row as live controls.
 *
 *   const h = liveRow(spec, row, {
 *     onSaved(row, body) {},    after any successful save (body = what was sent)
 *     onDeleted(row) {},
 *   });
 *   h.el           the .row element (data-id, data-name)
 *   h.row          the current row object (replaced after each save)
 *   h.refresh()    re-read the row from the store and redraw (options, computed cells, lock, retired)
 *   h.patch(body)  save other fields (e.g. a move); resolves to true when saved
 *   h.cell(key)    a column's cell element
 *   h.focus(key)   focus a column's control
 */
export function liveRow(spec, initial, hooks = {}) {
  const store = storeOf(spec);
  let row = initial;
  let queue = Promise.resolve(); // saves of one row go to the server in order
  const name = () => spec.label(row);
  const rowEl = el('div', { class: `row ${spec.rowClass || ''}`.trim(), role: 'row', dataset: { id: row.id } });

  const cells = spec.columns.map((col) => {
    const c = { col };
    c.ed = makeEditor(col, { draft: false, label: `${col.label} of ${name()}`, row: () => row, commit: (force) => commit(c, force), store });
    c.cell = el('div', { class: cellClass(col, !!c.ed.control) || null, role: 'cell', dataset: { col: col.key } }, col.lead ? col.lead(row) : null, c.ed.nodes);
    if (col.span) c.cell.style.gridColumn = `span ${col.span}`;
    return c;
  });

  const retireBtn = spec.retirable ? iconButton('archive', { class: 'retire', onClick: () => patch({ retired: !row.retired_utc }) }) : null;
  const deleteBtn = spec.noDelete ? null : iconButton('trash', { class: 'danger delete', onClick: remove });
  const handle = {
    el: rowEl,
    get row() { return row; },
    refresh() { row = store.get(spec.table, row.id) || row; draw(); },
    patch,
    cell: (key) => cells.find((c) => c.col.key === key)?.cell,
    focus: (key) => cells.find((c) => c.col.key === key)?.ed.focus?.(),
  };
  const actions = el('div', { class: 'actions', role: 'cell' }, spec.actions ? spec.actions(handle) : null, retireBtn, deleteBtn);
  rowEl.append(...cells.map((c) => c.cell), actions);

  /** Bring every control in line with `row`; the one being typed in is left alone. */
  function draw() {
    const lock = (spec.lock && spec.lock(row)) || {};
    const retired = !!row.retired_utc;
    const broken = spec.validate ? spec.validate(row) : null;
    rowEl.dataset.name = name();
    rowEl.classList.toggle('retired', retired);
    for (const c of cells) {
      const control = c.ed.control;
      if (!control || control !== document.activeElement) c.ed.show(row[c.col.key], row);
      if (!control) continue;
      // A saved row that breaks the table's rule (data from before the rule): mark the cell to fix.
      const flagged = !!broken && broken.key === c.col.key;
      if (c.ed.mark && control !== document.activeElement) c.ed.mark(flagged);
      if (flagged) c.cell.title = broken.error; else if (c.flagged) c.cell.removeAttribute('title');
      c.flagged = flagged;
      const label = `${c.col.label} of ${name()}`;
      if (c.ed.relabel) c.ed.relabel(label); else control.setAttribute('aria-label', label);
      const why = lock.fields && lock.fields[c.col.key];
      control.disabled = !!why;
      if (why && !c.locked) {
        // `badge: false` locks without the chip (the tooltip still says why).
        c.locked = lock.badge === false ? el('span', { hidden: true }) : el('span', { class: 'chip small lock-chip' }, lock.badge || 'locked');
        c.cell.append(c.locked);
      } else if (!why && c.locked) {
        c.locked.remove();
        c.locked = null;
        c.cell.removeAttribute('title');
        control.title = c.col.inputTitle || '';
      }
      if (why) { control.title = why; c.cell.title = why; }
    }
    if (retireBtn) {
      retireBtn.replaceChildren(icon(retired ? 'undo' : 'archive', { size: 14 }));
      retireBtn.title = retired ? `Restore (retired ${settings.fmtTime(row.retired_utc)})` : 'Retire: keep it for history, hide it from pickers';
      retireBtn.setAttribute('aria-label', `${retired ? 'Restore' : 'Retire'} ${name()}`);
      retireBtn.setAttribute('aria-pressed', retired ? 'true' : 'false');
    }
    if (deleteBtn) {
      deleteBtn.disabled = !!lock.delete;
      deleteBtn.title = lock.delete || 'Delete';
      deleteBtn.setAttribute('aria-label', `Delete ${name()}`);
    }
  }

  function commit(c, force = false) {
    const key = c.col.key;
    const r = c.ed.read();
    if (r.error) { toast(r.error); c.ed.show(row[key], row); return; }
    if (!force && same(r.value, row[key])) { c.ed.show(row[key], row); return; }
    // The table's own rule, on the row as it would become (a change that does not make things worse is let through).
    const bad = spec.validate ? spec.validate({ ...row, [key]: r.value }) : null;
    if (bad && !spec.validate(row)) {
      toast(bad.key === key ? bad.error : `${bad.error} Enter that first, then make this change.`);
      c.ed.show(row[key], row);
      return;
    }
    patch({ [key]: r.value }, c);
  }

  function patch(body, c = null) {
    queue = queue.then(async () => {
      try {
        row = await store.save(spec.table, row.id, body);
      } catch (e) {
        toast(sentence(e.message));
        if (c) c.ed.show(row[c.col.key], row); else draw();
        return false;
      }
      draw();
      // The saved control shows what the server stored (trimmed, upper-cased...) unless it is being edited again.
      if (c) flash(c.cell);
      if (hooks.onSaved) hooks.onSaved(row, body);
      return true;
    });
    return queue;
  }

  async function remove() {
    if (!confirm(`Delete ${spec.noun} "${name()}"?`)) return;
    try {
      await store.remove(spec.table, row.id);
    } catch (e) {
      const hint = e.status === 409 && spec.deleteHint ? ` ${spec.deleteHint}` : '';
      toast(`${sentence(e.message).replace(/\.$/, '')}.${hint}`, { ms: hint || e.status === 409 ? 8000 : 5000 });
      return;
    }
    rowEl.remove();
    if (hooks.onDeleted) hooks.onDeleted(row);
  }

  draw();
  return handle;
}

// ---------------------------------------------------------------- a new (unsaved) row

/**
 * A draft row: the same columns as empty controls, an accent bar, Save and
 * Cancel. Enter saves, Escape cancels.
 *
 *   const d = draftRow(spec, {
 *     fixed: {budget_subcategory_id: 4},   fields sent that have no column
 *     start: {item_category_id: 2},        values to begin with instead of the columns' defaults
 *     onSaved(row, again) {},              created: the caller swaps in a live row. again = it was saved
 *                                          with Enter (a caller that keeps adding opens the next draft)
 *     onCancel() {},                       the caller removes d.el
 *   });
 *   d.el, d.focus(), d.save()
 */
export function draftRow(spec, hooks = {}) {
  const store = storeOf(spec);
  let busy = false;
  const rowEl = el('div', { class: `row new ${spec.rowClass || ''}`.trim(), role: 'row' });
  const cells = spec.columns.map((col) => {
    const editable = !isReadOnly(col) && col.draft !== false;
    const c = { col, ed: null };
    c.cell = el('div', { class: cellClass(col, editable) || null, role: 'cell', dataset: { col: col.key } });
    if (col.span) c.cell.style.gridColumn = `span ${col.span}`;
    if (editable) {
      c.ed = makeEditor(col, { draft: true, label: `${col.label} of the new ${spec.noun}`, row: () => null, commit() {}, store });
      const start = hooks.start && col.key in hooks.start ? hooks.start[col.key] : resolve(col.default);
      c.ed.show(start ?? (col.kind === 'check' ? false : null), null);
      c.cell.append(...c.ed.nodes.filter(Boolean));
    }
    return c;
  });
  const saveBtn = iconButton('check', {
    class: 'primary save', title: spec.keepAdding ? 'Save (Enter saves and starts the next one)' : 'Save (Enter)',
    'aria-label': `Save the new ${spec.noun}`, onClick: () => save(false),
  });
  const cancelBtn = iconButton('x', { class: 'cancel', title: 'Cancel (Escape)', 'aria-label': `Discard the new ${spec.noun}`, onClick: cancel });
  rowEl.append(...cells.map((c) => c.cell), el('div', { class: 'actions', role: 'cell' }, saveBtn, cancelBtn));

  const focus = () => cells.find((c) => c.ed && c.ed.control)?.ed.focus();

  async function save(again = false) {
    if (busy) return;
    const body = { ...(hooks.fixed || {}) };
    let firstBad = null;
    for (const c of cells) {
      if (!c.ed) continue;
      const r = c.ed.read();
      c.ed.mark(!!r.error);
      if (r.error) { if (!firstBad) firstBad = { c, error: r.error }; continue; }
      if (r.value != null) body[c.col.key] = r.value; // an absent optional field is null
    }
    if (firstBad) { toast(firstBad.error); firstBad.c.ed.focus(); return; }
    const bad = spec.validate ? spec.validate(body) : null;
    if (bad) {
      const c = cells.find((x) => x.col.key === bad.key && x.ed);
      toast(bad.error);
      if (c) { c.ed.mark(true); c.ed.focus(); }
      return;
    }
    busy = true;
    saveBtn.disabled = true;
    let row;
    try {
      row = await store.save(spec.table, null, body);
    } catch (e) {
      toast(sentence(e.message));
      return;
    } finally {
      busy = false;
      saveBtn.disabled = false;
    }
    if (hooks.onSaved) hooks.onSaved(row, again);
  }

  function cancel() { if (hooks.onCancel) hooks.onCancel(); }

  // Enter saves and Escape cancels from anywhere in the row, except that a
  // <select> whose list may be showing keeps those two keys for itself.
  let listOpen = false;
  rowEl.addEventListener('mousedown', (e) => { if (e.target.tagName === 'SELECT') listOpen = true; });
  rowEl.addEventListener('change', () => { listOpen = false; });
  rowEl.addEventListener('focusout', () => { listOpen = false; });
  rowEl.addEventListener('keydown', (e) => {
    if (e.isComposing) return;
    const onSelect = e.target.tagName === 'SELECT';
    if (onSelect && (e.key === ' ' || e.key === 'F4' || (e.altKey && (e.key === 'ArrowDown' || e.key === 'ArrowUp')))) { listOpen = true; return; }
    if (e.key !== 'Escape' && e.key !== 'Enter') return;
    if (onSelect && listOpen) { listOpen = false; return; }
    if (e.key === 'Escape') { e.preventDefault(); cancel(); }
    else if (!e.target.closest('button')) { e.preventDefault(); save(true); }
  });

  return { el: rowEl, focus, save };
}

// ---------------------------------------------------------------- a whole table

/**
 * A framed, editable table for one reference table.
 *
 *   const t = refTable({
 *     ...spec,                       see the top of this file
 *     title: 'Accounts',             names the table for assistive tech
 *     sort: (a, b) => number,        row order when the table is built (default: by label)
 *     emptyText: 'No merchants yet.',
 *     staticHeader: true,            the header stays in the flow (a table further down a page)
 *     actionsWidth: '68px',
 *     keepAdding: true,              a draft saved with Enter is followed by the next one (columns
 *                                    marked `carry` start with the last row's value)
 *     onChange() {},                 a row was created, saved, retired or deleted
 *   });
 *   t.el                             the element to insert
 *   t.addDraft(returnFocusTo)        open (or focus) the new-row draft, right under the header
 *   t.setFilter(text)                show only rows containing every word
 *   t.setShowRetired(bool)           retired rows are hidden unless this is on
 *   t.counts()                       {total, retired, shown}
 *   t.refresh()                      redraw every row from the store (options, computed cells)
 *
 * Rows are sorted once, when the table is built: editing a name never makes
 * a row jump, and a new row stays where its draft was until the next visit.
 */
export function refTable(config) {
  const spec = config;
  const store = storeOf(spec);
  const handles = new Map(); // id -> liveRow handle
  let words = [];
  let showRetired = false;
  let draft = null;
  const fresh = new Set(); // rows created or edited since the filter last changed stay in view

  const header = headerRow(spec.columns);
  const note = el('div', { class: 'empty', hidden: true });
  const table = el('div', {
    class: `table ref-table live-table${config.staticHeader ? ' static-header' : ''}`, role: 'table', 'aria-label': config.title || spec.table,
    dataset: { table: spec.table },
  }, header, note);
  table.style.setProperty('--cols', gridTemplate(spec.columns, config.actionsWidth));

  const changed = () => { sync(); if (config.onChange) config.onChange(); };

  function add(row) {
    const h = liveRow(spec, row, {
      onSaved(saved, body) {
        fresh.add(saved.id); // an edited row stays in view even if it no longer matches the filter
        if ('retired' in body && saved.retired_utc && !showRetired) {
          toast(`Retired “${spec.label(saved)}”. Turn on “Show retired” to see it again.`, { info: true });
        }
        changed();
      },
      onDeleted(gone) { handles.delete(gone.id); fresh.delete(gone.id); changed(); },
    });
    handles.set(row.id, h);
    return h;
  }

  /** Apply the filter and the retired switch, and say why when nothing is left to show. */
  function sync() {
    let shown = 0;
    for (const [id, h] of handles) {
      const hit = fresh.has(id) || !words.length || (() => { const text = rowText(spec, h.row); return words.every((w) => text.includes(w)); })();
      const visible = hit && (showRetired || !h.row.retired_utc);
      h.el.hidden = !visible;
      if (visible) shown++;
    }
    const total = handles.size;
    let message = '';
    if (!shown && !draft) {
      if (!total) message = config.emptyText || `No ${spec.noun}s yet.`;
      else if (words.length) message = 'No rows match the filter.';
      else message = `Every ${spec.noun} is retired. Turn on “Show retired” to see them.`;
    }
    note.textContent = message;
    note.hidden = !message;
  }

  const sort = config.sort || ((a, b) => byText(spec.label(a), spec.label(b)));
  for (const row of [...store.rows(spec.table)].sort(sort)) note.before(add(row).el);
  sync();

  const self = {
    el: table,
    addDraft(returnFocusTo = null, start = null) {
      if (draft) { draft.focus(); return; }
      draft = draftRow(spec, {
        start,
        onSaved(row, again) {
          const h = add(row);
          fresh.add(row.id);
          draft.el.replaceWith(h.el);
          draft = null;
          changed();
          if (again && config.keepAdding) {
            // Saved with Enter: straight on to the next one, starting with what the columns marked `carry` had.
            const carried = Object.fromEntries(spec.columns.filter((c) => c.carry && row[c.key] != null).map((c) => [c.key, row[c.key]]));
            self.addDraft(returnFocusTo, carried);
          } else if (returnFocusTo) returnFocusTo.focus();
        },
        onCancel() { draft.el.remove(); draft = null; sync(); if (returnFocusTo) returnFocusTo.focus(); },
      });
      header.after(draft.el);
      sync();
      draft.focus();
    },
    setFilter(text) { words = fold(text).split(/\s+/).filter(Boolean); fresh.clear(); sync(); },
    setShowRetired(on) { showRetired = !!on; sync(); },
    counts() {
      const rows = [...handles.values()];
      return { total: rows.length, retired: rows.filter((h) => h.row.retired_utc).length, shown: rows.filter((h) => !h.el.hidden).length };
    },
    refresh() { for (const h of handles.values()) h.refresh(); sync(); },
  };
  return self;
}
