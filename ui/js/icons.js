// Inline SVG icons (16x16, stroke = currentColor), one set for every app.
//
//   icon('trash')            -> <svg class="icon icon-trash">
//   icon('plus', {size: 14})
//   registerIcons({rat: 'M...'})    an app's own, added to the set
//
// Buttons that show only an icon must carry an aria-label and a title: the
// label names the control for assistive technology and the title is the
// mouseover description.

// Each entry is either the `d` of one path or, when it starts with "<", the
// inner markup of the 16x16 viewBox. Strokes use currentColor, 1.6px, round
// caps and joins unless the markup says otherwise.
const PATHS = {
  plus: 'M8 3v10M3 8h10',
  trash: 'M3 4.5h10M6.5 4.5V3h3v1.5M4.5 4.5l.6 8.5h5.8l.6-8.5M6.8 7v4M9.2 7v4',
  check: 'M3 8.5l3.2 3.2L13 5',
  x: 'M4 4l8 8M12 4l-8 8',
  edit: 'M3 13l.6-2.8L10.9 3l2.1 2.1-7.3 7.3L3 13zM9.6 4.3l2.1 2.1',
  download: 'M8 2.5v8M4.8 7.5L8 10.7l3.2-3.2M3 13.5h10',
  upload: 'M8 10.5v-8M4.8 5.7L8 2.5l3.2 3.2M3 13.5h10',
  paperclip: 'M12.5 7.5l-4.6 4.6a2.6 2.6 0 01-3.7-3.7l5-5a1.8 1.8 0 012.5 2.5L6.9 10.7a.9.9 0 01-1.3-1.3l4.3-4.3',
  filter: 'M2.5 3.5h11l-4.2 5v4l-2.6 1v-5z',
  copy: 'M5.5 5.5v-3h8v8h-3M2.5 5.5h8v8h-8z',
  swap: 'M3 5.5h10M10.5 3L13 5.5 10.5 8M13 10.5H3M5.5 8L3 10.5 5.5 13',
  receipt: 'M4 2.5h8v11l-1.6-1-1.2 1-1.2-1-1.2 1-1.2-1-1.6 1zM6 5.5h4M6 8h4',
  refresh: 'M13 8a5 5 0 11-1.5-3.6M13 2.5v3h-3',
  // A cog: eight teeth around a hub (not a sun: the teeth are blocks joined at the rim).
  gear: 'M6.79 2.94L7.08 1.16L8.92 1.16L9.21 2.94L10.72 3.57L12.19 2.51L13.49 3.81L12.43 5.28L13.06 6.79L14.84 7.08L14.84 8.92L13.06 9.21L12.43 10.72L13.49 12.19L12.19 13.49L10.72 12.43L9.21 13.06L8.92 14.84L7.08 14.84L6.79 13.06L5.28 12.43L3.81 13.49L2.51 12.19L3.57 10.72L2.94 9.21L1.16 8.92L1.16 7.08L2.94 6.79L3.57 5.28L2.51 3.81L3.81 2.51L5.28 3.57ZM10.10 8a2.1 2.1 0 1 0 -4.20 0a2.1 2.1 0 1 0 4.20 0Z',
  archive: 'M2.5 3.5h11v3h-11zM3.5 6.5v6h9v-6M6.5 9h3',
  undo: 'M5.5 3L2.5 6l3 3M2.5 6h6.5a4 4 0 010 8H6',
  link: 'M6.8 9.2a2.6 2.6 0 003.7 0l2-2a2.6 2.6 0 00-3.7-3.7l-.7.7M9.2 6.8a2.6 2.6 0 00-3.7 0l-2 2a2.6 2.6 0 003.7 3.7l.7-.7',
  // Title bar actions shown as icons alone (css: .icon-only).
  sortDesc: 'M4.5 13V3M2 5.5L4.5 3 7 5.5M9.5 4.5h4.5M9.5 8h3.2M9.5 11.5h2',
  sortAsc: 'M4.5 3v10M2 10.5L4.5 13 7 10.5M9.5 4.5h2M9.5 8h3.2M9.5 11.5h4.5',
  // The Sort menu: one arrow down, one up.
  sort: 'M4.5 2v12M2 11.5L4.5 14 7 11.5M11.5 14V2M9 4.5L11.5 2 14 4.5',
  eye: 'M1.5 8s2.4-4.5 6.5-4.5S14.5 8 14.5 8 12.1 12.5 8 12.5 1.5 8 1.5 8zM8 6.2a1.8 1.8 0 100 3.6 1.8 1.8 0 000-3.6z',
  template: 'M2.5 2.5h11v3h-11zM2.5 8h4.5v5.5H2.5zM9.5 8h4v5.5h-4z',
  // Show / hide details: one row's (expand, collapse) or everything's (-all).
  expand: 'M4 3.5l4 4 4-4M4 8.5l4 4 4-4',
  collapse: 'M4 7.5l4-4 4 4M4 12.5l4-4 4 4',
  'expand-all': 'M4 5.5l4-3.5 4 3.5M4 10.5l4 3.5 4-3.5',
  'collapse-all': 'M4 2l4 3.5 4-3.5M4 14l4-3.5 4 3.5',
  chevronLeft: 'M10 3L5 8l5 5',
  chevronRight: 'M6 3l5 5-5 5',
  'arrow-up': 'M8 13V3.5M3.5 7.5L8 3l4.5 4.5',
  'arrow-down': 'M8 3v9.5M3.5 8.5L8 13l4.5-4.5',
  clock: 'M8 2.5a5.5 5.5 0 100 11 5.5 5.5 0 000-11zM8 5v3.2l2.1 1.3',
  // Move a row somewhere else.
  move: 'M2.5 5.5h9M9 2.5l3 3-3 3M13.5 10.5h-9M7 7.5l-3 3 3 3',
  // Add something inside a container: a box with a plus.
  'add-inside': 'M2.5 6.5v6h8v-2.5M2.5 6.5l1.6-2.5h4.4M10.5 2v5M8 4.5h5',
  // An open box.
  box: 'M2.5 5.5l5.5-2.5 5.5 2.5v6l-5.5 2.5-5.5-2.5zM2.5 5.5l5.5 2.5 5.5-2.5M8 8v6',
  more: '<circle cx="3.5" cy="8" r="1.2" fill="currentColor" stroke="none"/><circle cx="8" cy="8" r="1.2" fill="currentColor" stroke="none"/><circle cx="12.5" cy="8" r="1.2" fill="currentColor" stroke="none"/>',
  // The portal's pages.
  home: 'M2.5 7.5L8 2.5l5.5 5M4 6.5v7h8v-7M6.8 13.5v-4h2.4v4',
  user: 'M8 8.2a2.7 2.7 0 100-5.4 2.7 2.7 0 000 5.4zM2.8 13.5c.5-2.4 2.6-3.6 5.2-3.6s4.7 1.2 5.2 3.6',
  users: 'M6 7.8a2.4 2.4 0 100-4.8 2.4 2.4 0 000 4.8zM1.5 13c.4-2.1 2.2-3.2 4.5-3.2s4.1 1.1 4.5 3.2M10.6 3.2a2.4 2.4 0 010 4.4M12.2 9.9c1.3.4 2.1 1.5 2.3 3.1',
  key: 'M10.5 2.5a3 3 0 11-2.6 4.5L2.5 12.4V14h2.2v-1.6h1.6v-1.6h1.4l1.2-1.2a3 3 0 011.6-7.1zM11.2 5.3h.01',
  logout: 'M6.5 2.5h-4v11h4M10 5l3 3-3 3M13 8H6',
  external: 'M9.5 2.5h4v4M13.5 2.5L7.5 8.5M11.5 9.5v4h-9v-9h4',
  info: 'M8 2.5a5.5 5.5 0 100 11 5.5 5.5 0 000-11zM8 7.3v3.7M8 5.2h.01',
  warning: 'M8 2.5l6 10.5H2zM8 6.5v3M8 11.3h.01',
};

const NS = 'http://www.w3.org/2000/svg';

/** Add icons to the set (an app's own). Same form as the built-in ones: a path's `d`, or markup. */
export function registerIcons(more) { Object.assign(PATHS, more); }

/** An icon by name; {size} sets width and height (default 16), {title} adds a tooltip. */
export function icon(name, { size = 16, title } = {}) {
  const svg = document.createElementNS(NS, 'svg');
  svg.setAttribute('viewBox', '0 0 16 16');
  svg.setAttribute('width', size);
  svg.setAttribute('height', size);
  svg.setAttribute('class', `icon icon-${name}`);
  svg.setAttribute('fill', 'none');
  svg.setAttribute('stroke', 'currentColor');
  svg.setAttribute('stroke-width', '1.6');
  svg.setAttribute('stroke-linecap', 'round');
  svg.setAttribute('stroke-linejoin', 'round');
  svg.setAttribute('aria-hidden', 'true');
  svg.setAttribute('focusable', 'false');
  const body = PATHS[name] || '';
  if (body.startsWith('<')) {
    svg.innerHTML = body; // our own markup (the table above or registerIcons), never user data
  } else {
    const p = document.createElementNS(NS, 'path');
    p.setAttribute('d', body);
    svg.append(p);
  }
  if (title) {
    const t = document.createElementNS(NS, 'title');
    t.textContent = title;
    svg.prepend(t);
  }
  return svg;
}

// ---------------------------------------------------------------- the Burrow mark

/** Burrow's own colour: a violet, apart from every app's (Squirrel's brown, Packrat's teal, the planner's blue). */
export const BURROW_COLOR = '#6a4fa3';

// A burrow's mouth in a mound: the arch is the opening, the dark inside it
// the way in. Drawn like the apps' favicons: one shape on a rounded square.
const BURROW_SHAPE = '<path d="M3.2 13V9a4.8 4.8 0 019.6 0v4z" fill="#f3ecdf"/><path d="M5.7 13V9.4a2.3 2.3 0 014.6 0V13z" fill="#2b1d4a"/>';

/** The Burrow mark as SVG text (16x16 viewBox): for a favicon, or to inline. */
export const BURROW_SVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><rect width="16" height="16" rx="3" fill="${BURROW_COLOR}"/>${BURROW_SHAPE}</svg>`;

/** The Burrow mark as an element. */
export function burrowMark({ size = 20, title } = {}) {
  const svg = document.createElementNS(NS, 'svg');
  svg.setAttribute('viewBox', '0 0 16 16');
  svg.setAttribute('width', size);
  svg.setAttribute('height', size);
  svg.setAttribute('class', 'burrow-mark');
  svg.setAttribute('aria-hidden', 'true');
  svg.setAttribute('focusable', 'false');
  svg.innerHTML = `<rect width="16" height="16" rx="3" fill="${BURROW_COLOR}"/>${BURROW_SHAPE}`;
  if (title) {
    const t = document.createElementNS(NS, 'title');
    t.textContent = title;
    svg.prepend(t);
  }
  return svg;
}

/** An SVG document (text) as a data: URL, for <img src> or <link rel="icon">. */
export const svgDataURL = (text) => `data:image/svg+xml,${encodeURIComponent(text)}`;
