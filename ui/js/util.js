// Small DOM, text and number helpers shared by every Burrow app. Nothing here
// knows about an app's data: money, dates in a user's own format and the like
// stay in the app that has them.

/** Build an element: el('div', {class: 'x', onClick: fn, dataset: {id: 1}}, child, 'text', [more]). */
export function el(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  // A button is a plain button unless it says otherwise: inside a <form> (see
  // fieldScope) a typeless one would be the form's submit button, "clicked"
  // by Enter in any of its text boxes.
  if (tag === 'button') node.type = 'button';
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k === 'class') node.className = v;
    else if (k === 'dataset') Object.assign(node.dataset, v);
    else if (k.startsWith('on') && typeof v === 'function') node.addEventListener(k.slice(2).toLowerCase(), v);
    else if (k === 'style' && typeof v === 'object') Object.assign(node.style, v);
    else if (k === 'value' || k === 'checked' || k === 'disabled' && typeof v === 'boolean') node[k] = v;
    else if (v === true) node.setAttribute(k, '');
    else node.setAttribute(k, v);
  }
  for (const c of children.flat(Infinity)) {
    if (c == null || c === false) continue;
    node.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return node;
}

/**
 * A <form> that is only a boundary, never submitted (Enter in its boxes does
 * nothing beyond what their own handlers do). Groups of fields that belong
 * together (a table row, a popover) are wrapped in one so that browser
 * autofill and password-manager extensions, which treat every field outside
 * a form as one page-wide form, look at the few fields of the group being
 * used instead of re-scanning the thousands on a long page on every focus
 * and DOM change: that scan froze Firefox (Form Autofill, Keeper) for a
 * second or more while a date was being typed.
 */
export function fieldScope(attrs = {}, ...children) {
  const form = el('form', { autocomplete: 'off', novalidate: true, ...attrs }, ...children);
  form.addEventListener('submit', (e) => e.preventDefault());
  return form;
}

/** An SVG element (attributes are set as-is; children are nodes or text). */
export function svg(tag, attrs = {}, ...children) {
  const node = document.createElementNS('http://www.w3.org/2000/svg', tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k.startsWith('on') && typeof v === 'function') node.addEventListener(k.slice(2).toLowerCase(), v);
    else if (k === 'style' && typeof v === 'object') Object.assign(node.style, v);
    else if (k === 'dataset') Object.assign(node.dataset, v);
    else node.setAttribute(k, v);
  }
  for (const c of children.flat(Infinity)) {
    if (c == null || c === false) continue;
    node.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return node;
}

let toastTimer;
/**
 * Show a message at the bottom of the window: red for errors (default), dark
 * for {info: true}. {action: {label, onClick}} adds a button (e.g. Undo).
 * The page has one <div id="toast" class="toast" hidden> (the shell makes it
 * when the page does not).
 */
export function toast(msg, { info = false, ms = 5000, action = null } = {}) {
  let t = document.getElementById('toast');
  if (!t) { t = el('div', { id: 'toast', class: 'toast', hidden: true }); document.body.append(t); }
  // A bare message is the element's own text, so tests and screen readers read one string.
  if (action) {
    t.replaceChildren(el('span', {}, msg),
      el('button', { class: 'toast-action', onClick: () => { t.hidden = true; action.onClick(); } }, action.label));
  } else {
    t.textContent = msg;
  }
  t.classList.toggle('info', info);
  t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { t.hidden = true; }, ms);
}

/** A server message as a sentence: "that user already exists" -> "That user already exists". */
export const sentence = (s) => (s ? s[0].toUpperCase() + s.slice(1) : s);

/** Pick black or white text for a background hex colour ("#rrggbb"). */
export function contrastText(hex) {
  const n = parseInt(String(hex).replace('#', ''), 16);
  if (Number.isNaN(n)) return 'inherit';
  const r = (n >> 16) & 255, g = (n >> 8) & 255, b = n & 255;
  const lum = (0.299 * r + 0.587 * g + 0.114 * b) / 255;
  return lum > 0.6 ? '#000' : '#fff';
}

export function debounce(fn, ms = 200) {
  let t;
  return (...args) => { clearTimeout(t); t = setTimeout(() => fn(...args), ms); };
}

/** A plain number with fixed decimals and thousands separators: fmtNum(12.5, 4) -> "12.5000". */
export function fmtNum(n, decimals = 0) {
  if (n == null || n === '') return '';
  return Number(n).toLocaleString('en-US', { minimumFractionDigits: decimals, maximumFractionDigits: decimals });
}

/** plural(3, 'entry', 'entries') -> "3 entries"; plural(1, 'item') -> "1 item". */
export function plural(n, one, many = `${one}s`) {
  return `${fmtNum(n)} ${n === 1 ? one : many}`;
}

/** Case- and accent-insensitive text for matching what someone typed. */
export const fold = (s) => String(s ?? '').normalize('NFD').replace(/[̀-ͯ]/g, '').toLowerCase();

/** Compare two strings the way a person would sort them. */
export const byText = (a, b) => String(a ?? '').localeCompare(String(b ?? ''), undefined, { sensitivity: 'base', numeric: true });

/** Is the keyboard focus somewhere that takes typing (so page-level keys must stand back)? */
export function typingTarget(target = document.activeElement) {
  if (!target || !target.tagName) return false;
  const tag = target.tagName;
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || target.isContentEditable;
}

/** "3 days ago", "just now"... for an RFC 3339 time ("2026-11-05T21:32:10Z"). */
export function fmtAgo(v) {
  if (!v) return '';
  const secs = (Date.now() - new Date(v).getTime()) / 1000;
  if (secs < 90) return 'just now';
  const units = [[60, 'minute'], [3600, 'hour'], [86400, 'day'], [86400 * 30.44, 'month'], [86400 * 365.25, 'year']];
  let out = '';
  for (const [size, name] of units) {
    if (secs >= size) { const n = Math.floor(secs / size); out = `${n} ${name}${n === 1 ? '' : 's'} ago`; }
  }
  return out;
}

/**
 * An RFC 3339 time as this browser's wall clock, "YYYY-MM-DD HH:MM" (ISO
 * order: the default wherever an app has no date format of the user's own);
 * {date: true} gives the date alone. '' when it is not a time.
 */
export function fmtStamp(v, { date = false } = {}) {
  if (!v) return '';
  const d = new Date(v);
  if (isNaN(d)) return '';
  const p = (n) => String(n).padStart(2, '0');
  const day = `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
  return date ? day : `${day} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

/**
 * Small per-browser preferences of one app (collapsed boxes, a sort order...),
 * kept in localStorage under "<app>.<key>" as JSON. Every app is on the
 * portal's one origin, so the prefix is what keeps them apart.
 *
 *   const prefs = localPrefs('packrat');
 *   prefs.get('list.3.closed', [])    prefs.set('list.3.closed', [4, 9])    prefs.remove('list.3.closed')
 */
export function localPrefs(app) {
  const k = (key) => `${app}.${key}`;
  return {
    get(key, fallback = null) {
      try {
        const raw = localStorage.getItem(k(key));
        return raw == null ? fallback : JSON.parse(raw);
      } catch { return fallback; }
    },
    set(key, value) {
      try { localStorage.setItem(k(key), JSON.stringify(value)); } catch { /* private mode: not remembered */ }
    },
    remove(key) {
      try { localStorage.removeItem(k(key)); } catch { /* nothing to forget */ }
    },
  };
}

// ---------------------------------------------------------------- colours

/** The colours a palette offers (the planner's, Squirrel's and Packrat's set). */
export const PALETTE = ['#4e79a7', '#f28e2b', '#59a14f', '#e15759', '#76b7b2', '#edc948', '#b07aa1', '#ff9da7', '#9c755f', '#8a94a3', '#2a9d8f', '#5b6cff'];

// A user without a colour of their own gets one of these by position, so
// people are told apart without anyone configuring anything.
const USER_PALETTE = ['#4e79a7', '#f28e2b', '#59a14f', '#b07aa1', '#e15759', '#76b7b2', '#edc948', '#9c755f', '#ff9da7', '#bab0ac'];

/**
 * The colour that stands for a user ({id, color}): their own when set,
 * otherwise one by their position among `users` (every user, any order), or
 * by their id when the list is not at hand. The same rule in the portal and
 * in every app, so a person is the same colour everywhere.
 */
export function userColor(user, users = null) {
  if (!user) return 'transparent';
  if (user.color) return user.color;
  let i = (Number(user.id) || 1) - 1;
  if (users) {
    const at = [...users].sort((a, b) => a.id - b.id).findIndex((u) => u.id === user.id);
    if (at >= 0) i = at;
  }
  return USER_PALETTE[((i % USER_PALETTE.length) + USER_PALETTE.length) % USER_PALETTE.length];
}
