# The shared front end

One look and one set of modules for every Burrow app: the theme, the title
bar, the hash router, the widgets and the editable reference tables. Vanilla
ES modules and CSS, no build step, no dependencies. An app's own `static/`
holds only what is its own.

An app serves these files under `_ui/` beside its own (`web.Mount(appFS,
map[string]fs.FS{"_ui": ui.FS})`), pinned with the Burrow module version in
its `go.mod`. Everything is linked and imported **relatively**: a page works
at `/` on the app's own port and under `/<app>/` behind the portal without
knowing which.

## The page

Every app's `index.html` is these few lines (its own title, icon and
stylesheets apart):

```html
<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <meta name="color-scheme" content="light dark">
  <title>Squirrel</title>
  <link rel="stylesheet" href="_ui/css/tokens.css">
  <link rel="stylesheet" href="_ui/css/base.css">
  <link rel="stylesheet" href="css/ledger.css">
  <link rel="icon" href="data:image/svg+xml,...">
</head>
<body>
  <header class="topbar" id="topbar"></header>
  <main id="main"></main>
  <div id="toast" class="toast" hidden></div>
  <script type="module" src="js/app.js"></script>
</body>
</html>
```

The shell fills the header (and makes the three elements if a page leaves
them out). From `js/app.js` the shared modules are `../_ui/js/…`; from
`js/pages/x.js`, `../../_ui/js/…`.

## `js/shell.js`: title bar, router, user

```js
import { startApp, currentUser, updateUser, setVersion, navigate, portalURL, portalReady } from '../_ui/js/shell.js';

startApp({
  name: 'squirrel',            // the app's name in the portal's registry; marks it in the Burrow menu
  title: 'Squirrel',
  tagline: '…',                // the brand's tooltip
  icon: () => svgNode,         // the mark beside the name (optional; a node or a function returning one)
  pages: [
    { route: 'ledger', label: 'Ledger', load: () => import('./pages/ledger.js') },
    { route: 'list', label: 'List', load: …, under: 'lists' },    // highlighted as another page in the navigation
    { route: 'account', label: 'Account', load: …, nav: false },  // reached by links only
    { route: 'settings', label: 'Settings', load: …, gear: true },// the gear at the right
  ],
  defaultRoute: 'ledger',
  init: async ({ user }) => {},   // before the first page: reference data, preferences
  version: () => app,             // {version, date, build} after init (a value or a function; default: GET api/version)
  versionTitle: (info) => 'text', // appended to the version's tooltip
  userColor: (user) => '#rrggbb', // default (and when it returns nothing): util.js userColor(user)
  userMenu: [{ label, onClick }], // the app's own entries in the user menu (a list or (user) => list)
  rewriteHash: (raw) => raw,      // old routes: return what to show instead
  filterKey: false,               // true: Ctrl+F goes to the toolbar's .filter-box first
  portal: '../',                  // where the portal is; the portal's own page passes './'
  session: undefined,             // the portal's own page passes the session it already fetched
  me: undefined,                  // async () => user, instead of GET api/me
});
```

The title bar, left to right: the Burrow button `#btn-burrow` (a menu:
"Burrow home", then the installed apps with their icons, the current one
marked), the brand `.brand`, the pages `#nav`, the page's controls
`#toolbar`, the version `#app-version`, the gear `#btn-settings`, the user
`#user` (the button is `#user-menu`: "Account…" leads to the portal's
`#/account`, "Log out" posts to the portal and goes there).

Where things come from: the user from the app's own `GET api/me`
(`{"user": {id, name, color, is_admin}}`); the app list and logging out
from the portal, `<portal>api/session` and `<portal>api/auth/logout`. With no
portal one level up (development) the Burrow menu is a disabled "Burrow is
not running here" and the user menu has no way to log out.

A page is a module exporting `mount(ctx)`, which may return a cleanup
function. `ctx` is `{main, toolbar, params, setParams(obj, {replace}),
navigate(hash), setTitle(text), user}`. `main` and `toolbar` are fresh
**slots** inside `<main id="main">` and `#toolbar` (`display: contents`), so
a page that is still loading when the next one is asked for fills nothing
that is on screen; `<main>` itself gets `class="page-<route>"`, and `<body>`
`data-page` and `data-app`. Leaving a page closes its popover and dialogs.

`updateUser({name, color})` redraws the user button (an app that shows users
calls it when the current one changes); `currentUser()` is the user;
`setVersion(info)` redraws the version. `portalURL('#/users')` is an address
in the portal, and `portalReady()` a promise of the portal's session, or of
`null` when there is no portal: a page that links into the portal shows the
link only then. An app at the top of its host (`/`, as in development) has
nobody above it and does not ask.

## `js/api.js`

```js
import { makeReq, query, filesForm, NOT_MODIFIED } from '../_ui/js/api.js';
const req = makeReq('Squirrel');                     // options: {portal, onUnauthorized(path), headers: () => ({…})}
req('PATCH', `api/ref/${table}/${id}`, body)         // -> parsed JSON; null for 204; NOT_MODIFIED for 304
req('GET', 'api/ledger', undefined, { headers, onResponse(res) {} })
```

Paths are relative (`api/…`, never `/api/…`). The body is JSON, a `FormData`
or a `Blob`. A failure rejects with an `Error` whose message is the server's
`error` text and whose `status` is the HTTP status. A 401 sends the browser
to the portal's login (`loginURL()`: `<portal>?next=<this path>` with the
hash kept), unless `onUnauthorized` is given.

## `js/util.js`

`el(tag, attrs, ...children)` (a `<button>` is `type=button` unless told
otherwise), `svg(...)`, `fieldScope(attrs, ...children)` (a never-submitted
`<form>` around a group of fields), `toast(msg, {info, ms, action: {label,
onClick}})`, `debounce`, `sentence`, `contrastText(hex)`, `fmtNum(n,
decimals)`, `plural(n, one, many)`, `fold`, `byText`, `typingTarget()`,
`fmtAgo(utc)`, `fmtStamp(utc, {date})`, `localPrefs('packrat')` (`get`,
`set`, `remove` under `packrat.<key>` in localStorage), `PALETTE`, and
`userColor(user, users?)`: the one rule for a person's colour everywhere.

Money, dates in the user's own format and CSV are not here: they are the
app's that has them.

## `js/widgets.js`

| | |
|---|---|
| `popover(anchor, content, {align, flush, onClose, matchWidth, at})` | one floating panel at a time; returns `close` (`close.reposition()`, `close.element`) |
| `closePopover()` | |
| `menu(items, close)`, `menuButton(label, items, attrs)` | items: `{label, onClick}`, `{label, href}`, `{separator: true}`, `{note}`; each may have `icon` (a node), `current`, `hint`, `disabled`, `title`, `id`. `items` may be a function. `attrs.align: 'right'` lines the menu up with the button's right edge |
| `combo({options, value, placeholder, allowClear, onChange, onCreate, inputClass, title, nested})` | pick one by typing; options `{value, label, group, hint, color, path, pathColor}` |
| `multiSelect({label, options, selected, onChange, align, nested})` | a filter button with a checklist |
| `modal({title, body, actions, wide, narrow, onClose})` | actions `{label, primary, danger, onClick}` or `{spacer: true}`; `onClick` returning `false` keeps it open |
| `closeModals()`, `overlayOpen()` | |
| `promptText({title, label, value, maxLength, action, hint})` | resolves to the text or `null` |
| `confirmDialog({title, text, action, danger})` | resolves to `true` / `false` |

`nested: true` lays options out as boxes within boxes by their `path`.

## `js/refedit.js` and `js/refdata.js`: editable tables

```js
// state.js
import { makeRefData } from '../_ui/js/refdata.js';
import { configureRefTables } from '../_ui/js/refedit.js';
export const data = makeRefData({ tables: [...], load: () => api.ref(), create, update, remove });
export const { ref, saveRef, removeRef, onRefChange } = data;   // ref.items, ref.by.items.get(id)
configureRefTables({ store: data.store, fmtTime, fmtDate });    // once; the two formats are optional
```

`refTable(config)` is a whole table (`.el`, `addDraft(returnFocusTo)`,
`setFilter(text)`, `setShowRetired(bool)`, `counts()`, `refresh()`);
`liveRow(spec, row, hooks)` and `draftRow(spec, hooks)` are its rows, for a
table an app lays out itself (give that table the class `live-table`);
`makeEditor(col, ctx)` is one cell. The head of `refedit.js` documents the
spec and the columns. Column kinds: `text`, `int`, `check`, `select`,
`color`, `url`, `key`, and read-only `time` and `computed`; an app adds its
own with `registerKind('money', {editor, width, align})`, usually on top of
`inputEditor(col, ctx, {parse, format, cls, attrs})`. Also exported:
`optionsOf`, `rowText`, `gridTemplate`, `headerRow`, `asURL`, `PALETTE`.

A store is `{rows(table), get(table, id), save(table, id | null, body),
remove(table, id)}`; a spec may carry its own (`spec.store`).

## `js/icons.js`

`icon(name, {size, title})` from one set (the head of the file lists it),
`registerIcons({name: pathOrMarkup})` for an app's own, and the Burrow mark:
`burrowMark({size})`, `BURROW_SVG` (text), `BURROW_COLOR`, and
`svgDataURL(text)` for a favicon or an `<img>`.

## The styles

`css/tokens.css` is the palette (light and dark by the system's setting,
light on paper); `css/base.css` everything else. The classes an app builds
with:

- **Title bar**: built by the shell. In the toolbar: `.group` (joined
  buttons), `.spacer`, `.label`, `button.icon-only`, `.filter-box`,
  `button.primary`.
- **Tables**: `.table` with `--cols` (the grid template), `.row`,
  `.row.header` (the pinned band; `.table.static-header` keeps it in the
  flow), `.row.group-row`, `.row.total-row`, `.row.detail`, `.row.new`,
  `.row.retired`, cells `.num`, `.center`, `.mono`, `.actions`, `.caret`.
- **The top of a page**: the gap under the title bar is a sticky strip in
  the page colour (`main::before`) that reaches `1px + var(--gap-overlap)`
  into the content, so that a pinned `.row.header` rests under it without a
  seam. A page that begins with anything else (a card, a tile, a chart)
  must start below that reach, or the strip paints over its top edge: give
  the page's own wrapper `padding-top: calc(1px + var(--gap-overlap))`. Not
  `<main>`: the strip is inside it and moves down with its padding.
- **What may lie over the pinned band**: nothing that ends at its frame. The
  band (z-index 9) rests under the title bar (10), and the title bar's own
  strip (`.topbar::after`, in the page colour) stops `--gap-overlap` short
  of the band's top border; the rest of the gap is `main::before`'s (8),
  which lies under the band. An edge laid exactly on the border line is
  rounded onto it wherever a CSS pixel is not a whole number of device
  pixels (zoom 90% or 110%, a screen scaled to 125%), and the border fades
  or goes; it also cuts off the band's shadow above the border. So: an
  element above the band must stop at least `--gap-overlap` short of it, and
  anything meant to hide the rows in the gap belongs under the band, like
  `main::before`. `e2e/tests/07-band.spec.js` checks this, at 1x, 1.1x and
  1.25x, in both browsers.
- **Editing in place**: `.cell-input`, `.cell-select`, `.cell-text`,
  `.invalid`.
- **Bits**: `.chip` (`.small`, `.colored`), `.badge`, `.dot`, `kbd` /
  `.key-cap`, `.empty`, `.hint` (`.notice`), `.muted`, `.bad`, `.section`,
  `.card`, `.cards`, `.stat`.
- **Forms and dialogs**: `.field`, `.form-grid`, `.form-row`, `.check`;
  stacked forms `.login-card`, `.login-form`, `.login-field`, `.login-error`,
  `.pw-meter` (the portal's login and password pages).
- **A page of sections**: `.settings-layout`, `.settings-nav` (with
  `.settings-nav-group`), `.settings-body`.
- **Print**: the title bar, popovers and row actions are left out;
  `.print-only` shows on paper only.

## Moving an app onto this

What changes for code written against Squirrel's or Packrat's own copies:

- `index.html` loses its title bar markup; `app.js` becomes a `startApp()`
  call (pages as `load` functions).
- Every URL becomes relative; `api.js` is built on `makeReq`.
- `ctx.main` is a slot, not `<main>`: a class toggled on it is not on
  `<main>` (descendant selectors still match).
- `refedit.js` no longer imports the app's `state.js`: call
  `configureRefTables` once. `rowActions(row)` (Packrat) is `actions(handle)`
  with `handle.row`. Colour columns where "no colour" is a value say
  `auto: true`. Squirrel's `money` kind and its date widgets (`dateInput`,
  `dateRange`) stay in Squirrel, registered and built on top of these.
  Packrat's "Enter saves and opens the next draft" is `keepAdding: true`.
- The dot before a name is `.dot` (`.owner-dot` still works); an editable
  table of an app's own takes `.live-table`.
- `menuButton`'s menu toggles shut on a second click and its `align` comes
  out of the attributes; a dialog focuses its first field, else its first
  action.
- Squirrel's `PALETTE` loses `#bab0ac` and Packrat's `#2e8540` and `#d62828`
  for one shared set.
