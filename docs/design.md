# Burrow: design and the app contract

Burrow is the portal the home server's web tools live behind, and the library
they share. This file is the contract between the portal, the library and an
app; the README says how to install and use it.

```
browser / other programs
        │ https :443            (plain http :80 redirects)
┌───────▼───────────────────────────┐
│ burrow (portal)                   │  TLS, login, sessions, API tokens,
│   /            launcher, admin    │  users, updates
│   /api/...     portal API         │
│   /<app>/...   reverse proxy ─────┼──► unix socket /run/<app>/<app>.sock
└───────────────────────────────────┘      the app: own repo, binary, unit
        PostgreSQL database "burrow":  schema Core (portal) + one schema per app
```

Decided, not open: path prefixes on one host name; a reverse proxy to separate
processes over unix sockets; one database with a schema per app; everyone who
can log in can use every app (no per-app access); updates follow the latest
`v*` git tag; Debian 13, systemd, no containers.

## 1. Names and places

| Thing | Value |
|---|---|
| Go module | `github.com/lopezec007/burrow` (Go 1.26.6; the portal's `main.go` is at the repo root, like the apps) |
| Binary, system user and group, database, database role | `burrow` |
| Portal's schema | `Core` |
| Group role every app's database role is a member of | `burrow_apps` (NOLOGIN) |
| Configuration | `/etc/burrow/burrow.env` |
| App registry | `/etc/burrow/apps.d/<name>.conf` (+ `<name>.svg`); the portal's own entry is `/etc/burrow/burrow.conf` |
| State | `/var/lib/burrow/` : `tls/`, `backups/`, `update/{requests,status,log}/` |
| Scripts shared with app installers | `/usr/local/lib/burrow/` : `install-lib.sh`, `update.sh`, `burrow-cert.sh`, `lego` |
| Session cookie | `__Host-burrow-session` (HttpOnly, Secure, SameSite=Strict, Path=/) |

An app name matches `^[a-z][a-z0-9-]{0,30}$` and is not one of the portal's
own top-level paths: `api`, `_ui`, `css`, `js`, `img`, `static`, `burrow`,
`login`, `logout`, `favicon.ico`, `robots.txt`.

SQL conventions are Squirrel's and Packrat's: `Capitalized_Snake_Case`
identifiers written unquoted (so PostgreSQL folds them: `Core.Users` is
`core.users` in psql), `PK_`/`FK_`/`UN_`/`CK_`/`IX_`/`TR_`/`VW_` prefixes,
time columns suffixed with their zone (`Created_UTC`, `..._LPT`), numbered
migration files that are never edited once released.

## 2. The database

One database `burrow`. The portal's role `burrow` owns schema `Core`; each
app's role (peer authentication over the local socket, as before) owns the
schema named after it and is a member of `burrow_apps`.

An app connects with `search_path = <app>, core`, so its SQL stays
unqualified: `FROM Users` is `Core.Users`, `CREATE TABLE` lands in the app's
schema. Each schema has its own `Schema_Migrations`; the migration runner
addresses it as `current_schema()`.Schema_Migrations, never unqualified.

### Core (migrations in `core/migrations/`, applied by the portal on start)

```
Users         ID smallserial PK, Name varchar(127) UNIQUE, Color char(7) NULL ('#rrggbb'),
              Is_Virtual bool, Is_Admin bool, Password_Hash varchar(255) NULL (argon2id PHC)
              CK: not (Is_Virtual and (Password_Hash is not null or Is_Admin))
              trigger: making a user virtual clears the password and admin flag and deletes their sessions and devices
User_Sessions Token_Hash bytea PK (SHA-256 of the cookie token), User_ID -> Users ON DELETE CASCADE,
              Created_UTC, Last_Seen_UTC
API_Tokens    ID serial PK, App varchar(31), Name varchar(63), UNIQUE (App, Name),
              Token_Hash bytea UNIQUE, Created_UTC, Last_Used_UTC NULL
Devices       ID serial PK, User_ID -> Users ON DELETE CASCADE, Name varchar(63) (what the phone calls itself),
              Token_Hash bytea UNIQUE (SHA-256 of the device's token), Created_UTC, Last_Seen_UTC      (migration 0002)
Device_App_Tokens  Device_ID -> Devices ON DELETE CASCADE, App varchar(31), PK (Device_ID, App),
              Token_Hash bytea UNIQUE, Created_UTC, Last_Used_UTC NULL
UTC_Now()     as in Squirrel
```

A device is a phone the Burrow app has signed a user in on: a session of
another shape. It holds a token of its own (`bd_...`, good for the portal's
`/api/device` routes and nothing else) and mints, for each app of the suite
that the phone uses, an app token (`ba_...`) that is the user at that one app
(section 3, "Proxying"). Only the SHA-256 of either is kept. A device lasts
as a session does: until unused for 60 days (using any of its tokens is a
use), until it is signed out (on the phone, or under Account in the portal),
and until its user's password is changed or reset, or the user is made
virtual or deleted. Its app tokens go with it.

`burrow_apps` gets `USAGE` on `Core`, and on `Core.Users`
`SELECT (ID, Name, Color, Is_Virtual, Is_Admin)` and `REFERENCES (ID)`: apps
read users and point foreign keys at them, and cannot see password hashes,
sessions, devices or tokens, nor change a user. The grants are made by the Core
migration itself, inside a `DO` block that skips them when the role does not
exist (scratch and test databases).

Users are managed in the portal only. A user that an app's rows refer to
cannot be deleted (the foreign key refuses; the portal says which app).
A virtual user is an owner that is not a person (a couple's "Joint"): it
cannot log in and is not offered on the login page. Admins manage users,
API tokens and updates; everything else is the same for everyone. The first
user of a new installation is an admin, and the last admin cannot be
demoted, made virtual or deleted.

### Go packages (importable by apps)

```go
// github.com/lopezec007/burrow/db
type Options struct {
    App        string            // application_name
    Loc        *time.Location    // session time zone; nil leaves the server's
    SearchPath string            // e.g. "squirrel, core"; "" leaves it
    Params     map[string]string // further runtime parameters (e.g. jit=off)
}
func Open(ctx context.Context, dsn string, o Options) (*pgxpool.Pool, error)

type Migrator struct {
    FS      fs.FS  // holds Dir/NNNN_name.sql
    Dir     string // "migrations"
    App     string // for messages ("install a newer squirrel")
    LockKey int64  // advisory lock, distinct per app
    Before  func(ctx context.Context, current, target int) error // before migrating a schema already in use
}
func (m Migrator) Run(ctx context.Context, pool *pgxpool.Pool) (applied []string, err error)

type BackupOptions struct {
    Schema string // dump only this schema (pg_dump -n); "" = the whole database
    Prefix string // file name prefix, e.g. "squirrel-pre-migration"
    Label  string // e.g. "v14"
    Keep   int    // newest files with Prefix to keep; 0 = all
}
func Backup(ctx context.Context, dsn, dir string, o BackupOptions) (path string, err error)

// github.com/lopezec007/burrow/core
func Migrate(ctx context.Context, pool *pgxpool.Pool) ([]string, error) // the Core schema, into current_schema()
type User struct { ID int64; Name string; Color *string; IsVirtual, IsAdmin bool }  // JSON: id, name, color, is_virtual, is_admin
func Users(ctx context.Context, q Querier) ([]User, error)        // what an app may read, by name
func UserByID(ctx context.Context, q Querier, id int64) (User, error)
func UserByName(ctx context.Context, q Querier, name string) (User, error)

// github.com/lopezec007/burrow/testdb
// A throwaway pair of schemas (t_<hex>_core with Core migrated, t_<hex> for the app)
// in the database named by the environment variable; dropped when the test ends.
// The pool's search_path is "t_<hex>, t_<hex>_core". Skips the test when the variable is unset.
func New(t testing.TB, o Options) *pgxpool.Pool   // Options{EnvVar, App, Loc, Params}
func AddUser(t testing.TB, pool *pgxpool.Pool, name string) int64

// github.com/lopezec007/burrow/web
func Static(fsys fs.FS, live bool) http.Handler  // Squirrel's: ETags, gzip, hashed URLs, import map, modulepreload
func Gzip(h http.Handler) http.Handler
func Mount(base fs.FS, mounts map[string]fs.FS) fs.FS   // e.g. {"_ui": ui.FS}

// github.com/lopezec007/burrow/ui
var FS fs.FS   // css/..., js/... : the shared front end (section 5)

// github.com/lopezec007/burrow/app
type Identity struct {
    Auth   string // "session" (a logged-in browser, or an app on a signed-in phone), "token" or "dev"
    UserID int64  // the logged-in user; 0 for a token
    Token  string // the API token's name; "" for a session
}
func Listen(addr string) (net.Listener, error)  // "unix:/run/x/x.sock" (stale socket removed, mode 0660) or "host:port"
type Guard struct {
    DevUser int64    // > 0: every request is this user (Auth "dev"); for development and e2e tests
    Public  []string // exact paths served without an identity; "/api/version" always is
}
func (g Guard) Wrap(next http.Handler) http.Handler // 401 {"error":"not logged in"} without an identity
func From(ctx context.Context) (Identity, bool)
func Serve(ctx context.Context, ln net.Listener, h http.Handler) error // until ctx is done, then a graceful shutdown
func SecurityHeaders(h http.Handler) http.Handler
```

`internal/tlsserve` (the certificate, the reloader, the listener that
redirects plain HTTP) is the portal's alone.

## 3. The portal

### URL space

| Path | |
|---|---|
| `/` | The portal's page (hash router): `#/apps` (the launcher), `#/account` (your name, colour and password, and the phones you are signed in on), and for admins `#/users`, `#/tokens`, `#/updates`. Without a session it shows the login page. `?next=/squirrel/` is where to go after logging in (the fragment the browser carried over is appended). |
| `/api/...` | The portal's API (below). |
| `/_ui/...`, `/css/...`, `/js/...` | The shared front end and the portal's own files. |
| `/<app>` | 308 to `/<app>/`. |
| `/<app>/...` | Proxied to the app with the prefix removed. |

### API

```
GET    /api/version                {version, date, build}                                   (public)
GET    /api/session                {user: {id,name,color,is_admin}|null,                    (public)
                                    users: [{id,name,color,has_password}]   (who can log in; as Squirrel had it)
                                    first_user: bool,
                                    apps: [{name,title,description,href,icon,up,version}]    (only when logged in; icon = SVG text)
                                    burrow: {version, date, build}}
POST   /api/auth/login             {user_id, password}          as in Squirrel 0.7 (same rules, limiter, argon2id)
POST   /api/auth/first-password    {user_id, password}
POST   /api/auth/first-user        {name, password}
POST   /api/auth/logout
POST   /api/auth/password          {current_password, new_password}      other sessions end, and every phone is signed out
POST   /api/auth/device            {user_id, password, name} -> 201 {token, device, user}   signs a phone in: the password is checked
                                          as a login's (same limiter; 401, 429), no cookie is set; name is what the phone calls
                                          itself (1 to 63 characters); device = {id, name, created_utc, last_seen_utc, apps: [name]}
GET    /api/device                 device  {device, user: {id,name,color,is_admin}, apps (as the session's), burrow}
POST   /api/device/tokens          device  {app} -> {app, token}: this device's token for the app, replacing the one before
                                          (404 {"error": "no such app"} when it is not installed)
DELETE /api/device/tokens/{app}    device  204, also when there was none
DELETE /api/device                 device  204: signs the phone out; its app tokens go with it
GET    /api/devices                your own phones [{id, name, created_utc, last_seen_utc, apps: [name]}]
DELETE /api/devices/{id}           signs one of them out (204; 404 when it is not yours)
GET    /api/users                  every user {id,name,color,is_virtual,is_admin,has_password}
POST   /api/users                  admin  {name, color?, is_virtual?, is_admin?, password?}
PATCH  /api/users/{id}             admin  partial (+ password?); anyone may PATCH their own name and color
DELETE /api/users/{id}             admin  409 when an app's rows refer to the user
POST   /api/users/{id}/reset-password   admin  {password?}: clears the password, sessions and devices; the user chooses a new one at the next login
GET    /api/tokens                 admin  [{id, app, name, created_utc, last_used_utc}]
POST   /api/tokens                 admin  {app, name} -> {..., token}   the token is shown this once
DELETE /api/tokens/{id}            admin
GET    /api/updates                admin  [{name, title, running, installed, latest, update, ahead, notes, last_from, last_to,
                                          state, message, checked_utc, updated_utc}]
POST   /api/updates/check          admin  asks for a check of every component
POST   /api/updates/{name}/install admin  {password} (the admin's own, checked again); 409 when update is ""
POST   /api/updates/install-all    admin  {password, names?}: Update all, an install of each named component (409 when one has
                                          no update or is being updated), or without names of each that has an update (409: none)
GET    /api/updates/{name}/log     admin  text/plain, the last run
GET    /api/updates/{name}/notes   admin  {pending, last}: release notes, each null or {from, to, releases, more} (see Release notes)
```

`password` on the users routes is the caller's own, required (403 when missing
or wrong, through the login limiter) when the request makes someone an admin
or resets an admin's password: otherwise an admin's cookie alone could mint an
admin whose password it knows and get past the check on installing.

The routes marked *device* are a signed-in phone's: they take
`Authorization: Bearer <the device's token>` and nothing else (a session
cookie is not looked at there, and the cross-site check below passes them
by: there is no cookie for another site's page to ride on). Without a live
device's token they answer `401 {"error": "not signed in"}` with
`WWW-Authenticate: Bearer`. A device's token in turn opens nothing else: the
rest of this API goes by the session cookie alone, and the apps take only
the app tokens a device mints. That is what the Burrow app for Android is
built on: it signs in once and hands each of the suite's apps on the phone
the token for its own app.

Errors are `{"error": "message"}` with Squirrel's status codes. A request that
changes something is refused (403) when the browser says it comes from
another site (`Sec-Fetch-Site`, `Origin`); this covers the proxied apps too,
so apps do not repeat it.

Command line, for installers: `burrow token add -app <app> -name <name>`
prints a new token; with `-stdin` it stores the token read from standard
input instead (to carry an existing one over). It takes `-db` and `-schema`
like the server (`BURROW_DATABASE_URL`, `BURROW_SCHEMA`). `burrow -version`.

### Proxying `/<app>/...`

1. The app must be in the registry; its socket must answer (else a 502 page
   naming the app, or JSON for `/api/` paths).
2. Who is asking:
   - a session cookie: `X-Burrow-Auth: session`, `X-Burrow-User: <id>`;
   - `Authorization: Bearer <app token>`, a token a signed-in phone minted
     for this app (`ba_...`), on any path of the app: the device's user,
     told to the app exactly as a session is (`X-Burrow-Auth: session`,
     `X-Burrow-User: <id>`); the `Authorization` header is not passed on,
     and there is no cross-site question. One that is no longer good (the
     phone was signed out, it is another app's, or it is the device's own
     `bd_...` token) is `401 {"error": "not signed in"}` with
     `WWW-Authenticate: Bearer`, whatever cookie came with it: never a
     redirect, and never a fall back on the cookie;
   - `Authorization: Bearer <token>` on one of the app's `TOKEN_PATHS`, the
     token being one issued for that app: `X-Burrow-Auth: token`,
     `X-Burrow-Token: <name>`, and the `Authorization` header is not passed on;
   - neither: for `GET` of a page (not under `/<app>/api/`, `Accept` includes
     `text/html`) a 303 to `/?next=<path and query>`; otherwise
     `401 {"error": "not logged in"}` (with `WWW-Authenticate: Bearer` on token paths).
3. A path that is not already clean, or that carries an encoded slash,
   backslash or dot segment, is refused (400): what the portal checked must be
   what the app sees.
4. The request is forwarded with the prefix stripped, any `X-Burrow-*` header
   the client sent removed, the session cookie removed from `Cookie`, and
   `X-Forwarded-Prefix: /<app>`, `X-Forwarded-Proto`, `X-Forwarded-Host`,
   `X-Forwarded-For` set. Responses stream (server-sent events work); request
   bodies are not buffered or limited by the portal.

The portal asks an app for `GET /api/version` straight over its socket to
show whether it is up and what it runs.

### The registry: `/etc/burrow/apps.d/<name>.conf`

`KEY=VALUE` lines, `#` comments, optional double quotes; parsed, never
executed. Read again whenever a file in the directory changes.

```
NAME=squirrel                         # must equal the file's base name
TITLE=Squirrel
DESCRIPTION="Personal finance"
SOCKET=/run/squirrel/squirrel.sock
UNIT=squirrel.service
BINARY=/usr/local/bin/squirrel
REPO=/home/someone/Git/squirrel       # the checkout install.sh was run from; what the updater updates
TOKEN_PATHS="/api/v1/"                # space separated; paths within the app that take an API token
ORDER=20                              # position in the launcher
```

`<name>.svg` beside it is the app's icon (16x16 viewBox, drawn to sit on the
app's own colour, as the favicons are). `/etc/burrow/burrow.conf` has the
same shape for the portal itself (`NAME=burrow`, `UNIT`, `BINARY`, `REPO`).

### Sockets

An app's unit has `RuntimeDirectory=<app>` (mode 0750, owned by the app's
user and group) and listens on `/run/<app>/<app>.sock` (mode 0660). The
`burrow` user is made a member of the app's group, so the portal, and
nothing else, can connect. That is what makes `X-Burrow-User` trustworthy.

### Updates

The portal never runs anything privileged. To ask for work it creates an
empty file `/var/lib/burrow/update/requests/<action>-<name>`, `<action>` being
`check` or `install` and `<name>` `burrow` or an app's name. The installers
leave a third, `installed`, after every successful run (`burrow_restart`).
`burrow-update.path`
(`DirectoryNotEmpty=`) starts `burrow-update.service` (root, oneshot), which
runs `/usr/local/lib/burrow/update.sh`: for each request whose name passes the
pattern and names a registered component, remove the file and

- `check`: as the checkout's owner, `git fetch --tags`; the latest tag is the
  highest `v*` by version order;
- `install`: the same, then refuse a checkout with local changes; check the
  tag out (detached); build `dist/<name>` as the checkout's owner; run the
  repo's `deploy/install.sh dist/<name>` as root (with `BURROW_UPDATER=1`,
  so that it leaves no `installed` request of its own);
- `installed`: record the release tag the checkout is at as installed (`""`
  when it is at none), with the time and "deploy/install.sh installed
  <git describe>" as the message; then a check. Nothing in the checkout
  changes. For one component, `install` wins over `installed`, and that over
  `check`.

The portal's requests come first, then the apps' in the order found. A run
does at most one install, its last: what comes after it is put back as
requests (as user `burrow`, before the install starts, so the portal shows
them queued and they outlive a run that is stopped), and the path unit starts
the updater again when the run has ended. So each install has the unit's
time limit (45 min) to itself, and an app's install, after the portal's, runs
the update.sh and install-lib.sh that it left. A failure is one component's:
its status says so and the others go on. A status still `checking` or
`installing` when a run starts (it holds the lock, so it is the only one) was
left by a run that was stopped, and is made `failed`, with that as the
message.

Only the file's name is ever read. Results go to
`update/status/<name>.json`:

```json
{"name": "squirrel", "state": "idle|checking|installing|failed",
 "installed": "v0.8.0", "latest": "v0.8.1",
 "checked_utc": "2026-11-30T19:02:11Z", "updated_utc": "…", "message": "…"}
```

(`installed` is the tag the checkout is at after the last install, by the
updater or by hand; a field that is not known is `""`. The portal reports a
further state, `queued`, while a request file waits to be picked up), the
run's output to `update/log/<name>.log` and release notes to
`update/notes/` (below). `requests/` is the portal's
(`burrow:burrow`, 0700; the installers write there as user `burrow`);
`status/`, `log/` and `notes/` are root's, readable by group `burrow`.

What runs (`running`, from the component's `/api/version`) is the truth;
`latest` is only as fresh as the last check. The portal compares them by
version (`updates.Compare`: numeric parts, not text, so v0.10.0 > v0.9.9):
`update` is `latest` when it is newer than what runs, or when nothing answers
or the version cannot be compared, and `""` otherwise; `ahead` is true when
what runs is newer than `latest`. The page offers Install only for `update`
("Install v0.8.2"), and the API refuses an install without one (409), since
the updater would install the newest tag whatever the page showed: possibly
the very release already running. The page asks for a check by itself when
it opens on a check older than ten minutes (one minute when a row is
`ahead`), once per visit and never while a request is under way.

Update all (`install-all`) is an install of each component with an `update`,
after one confirmation that lists them (component, running -> update) and
takes the admin's password; the page sends the names it listed, so that what
is installed is what was confirmed. Pressed when the page's news is stale by
the rule above, it checks first and then confirms what the check found: a
release tagged since the last check would be installed anyway (an install
fetches again), and the list should say so. The requests are left portal
first, so the updater takes the portal first even if it starts before it has
seen the rest; the updater then installs them one per run as above. The page
keeps polling through the portal's restart and shows each row's own state;
which components it asked for is kept for the tab (sessionStorage), and when
none is busy any more it says how each went (the version it runs, or that
it failed: a failed install leaves the previous version running).

### Release notes

When the page offers an update it says, briefly, what it brings: in the
Install confirmation, folded under each component in Update all's (a
`<details>`, closed), and behind the row's "What's new". After an install
the row's "What changed" shows what that update brought (from -> to) until
the next install replaces it. Each component's notes come from its own
repository: a `CHANGELOG.md` at its root, **read from the release tag, never
from the working tree**. This is the format every component's changelog
follows:

```markdown
# Changelog

## 0.5.0 (2026-12-02)

### Changed
- One line per change, written for the person using the app.

### Fixed
- One line per fix.
```

- Newest release first. A release starts at a line `## X.Y.Z`: `##`, white
  space, its tag without the `v` (a `v` is accepted; one to four numeric
  parts, as the tags), and optionally white space and anything in brackets,
  shown as its date. The line must be exactly that: `## 0.5.0 - 2026-12-02`
  or `## [0.5.0]` is not a release.
- Under it, `### Title` lines open sections (by convention *Changed* and
  *Fixed*; whatever titles there are are shown, cut to 40 characters), each
  holding bullets: lines starting `- ` or `* ` at the left margin. A
  bullet's following lines that are indented continue it. Bullets before any
  `###` belong to an untitled section.
- A bullet is plain text: shown as written, so Markdown (`**`, `[a](b)`,
  backticks) shows as its characters; no HTML, no links.
- Any other `#` or `##` line ends the release (`## Unreleased`, for
  instance, is never shown); everything else (prose, blank lines, deeper
  headings' text, numbered lists) is ignored.
- A release whose entry is missing, or has no bullets, is told instead by its
  release commit's subject (`0.5.0: a layout that fills the width;
  compartments as places`: the version and colon go, the rest is split at
  `; `), and the page says that is what it is ("No changelog entry: this is
  the release commit's summary"). A release neither tells anything about (a
  subject that is the version alone) is left out, and when no release in
  the range says anything, nothing is shown at all.

What is shown is the releases after what runs (when its version does not
compare: after the last install recorded; when neither is known, the latest
release alone), up to the latest, newest first, each under its version and
date. At most 5 releases, 6 bullets in each (its sections together) and 160
characters in a bullet (cut with "…"), the rest counted honestly ("and 3
more changes", "and 2 more releases").

The updater produces the notes after each fetch, as the checkout's owner,
from git objects alone, and they never fail a check or an install (one that
cannot be read is skipped and the log says so):

- `update/notes/<name>.txt`, written after every fetch, for the releases up
  to the latest tag; `update/notes/<name>.last.txt`, after an install
  (the updater's, or by hand through `installed`, when the tag changed), for
  the releases from the tag installed before to the one installed;
- one record per line: `to TAG`, `from TAG`, `r TAG SUBJECT` for each of the
  newest 200 release tags up to `to` (`git for-each-ref`, the tag's commit
  subject, cut to 300 bytes), and `c LINE` for each line of `to`'s
  `CHANGELOG.md`: only when that is a plain file in the tag's tree (`git
  ls-tree`: not a link, directory or submodule), and only its first 256 KiB
  (the newest entries come first) and of each line its first 1000 bytes;
- control characters are stripped there (`tr`), so a record cannot span
  lines; the file is written beside and renamed into place, 0640 root:burrow.

The portal (`internal/portal/updates/notes.go`) reads a notes file only when
it is a regular file of at most 512 KiB (`lstat`: never through a link),
ignores records it does not know, checks every tag against the release
pattern, uses the pending notes only when their `to` is the status's
`latest`, and cuts, as above, text it treats as untrusted: invalid UTF-8,
control, bidirectional-override and zero-width-direction characters are
removed and white space collapsed. `GET /api/updates` says whether there
are notes (`notes`; `last_from`/`last_to`), and `GET
/api/updates/{name}/notes`, behind the same admin guard, returns them:

```json
{"pending": {"from": "v0.4.1", "to": "v0.5.0", "more": 0,
             "releases": [{"version": "0.5.0", "date": "2026-12-02", "source": "changelog|commit", "more": 0,
                           "sections": [{"title": "Changed", "items": ["…"]}]}]},
 "last": null}
```

The page puts every string in as text (`textContent`), never as markup.

## 4. What an app does

- Serves everything relative: `href="css/app.css"`, `fetch('api/ref')`,
  relative ES-module imports. It works at `/` on its own port (development)
  and under `/<app>/` behind the portal without knowing which. Pages are
  routed by the hash.
- Listens where `-addr` (`<APP>_ADDR`) says: `unix:/run/<app>/<app>.sock`
  in production. No TLS, no login, no session cookie, no cross-site check of
  its own.
- Wraps its API in `app.Guard`. `-dev-user <name>` (`<APP>_DEV_USER`) makes
  every request that Core user, for `make run` and the e2e tests, where
  there is no portal.
- Takes `Identity.Auth == "session"` to mean a user is asking, and does not
  ask how: it is a logged-in browser or an app on a signed-in phone (the
  suite's Android apps, let in through the Burrow app), and the portal tells
  both the same way. Nothing in an app changes for its phone app to come in
  as a user; no `TOKEN_PATHS` entry is needed for it either.
- Serves `GET /api/version` `{version, date, build, ...}` without an identity
  and `GET /api/me` `{"user": {id, name, color, is_admin}}` (the identity's
  user; 401 for a token).
- Accepts API tokens (`Identity.Auth == "token"`) only where it means to
  (Squirrel: `/api/v1/`), and lists those paths in `TOKEN_PATHS`.
- Keeps its tables in its own schema, reads `Users` from Core through the
  search path, and has foreign keys to `Users (ID)`.
- Development and test databases are scratch databases of the app's own
  (`squirrel_dev`, `squirrel_e2e`) holding both schemas: the app's devtool
  creates schemas `core` and `<app>`, runs `core.Migrate` and then its own
  migrations.
- Its `deploy/install.sh` sources `/usr/local/lib/burrow/install-lib.sh`
  (so Burrow is installed first) and registers the app.
- Keeps a `CHANGELOG.md` at the root of its repository, an entry per
  release in the format of section 3, "Release notes", committed before the
  release is tagged: the Updates page shows it when it offers the update.
- Its installers are tried as root before they reach a server, without
  being root: `deploy/rehearse/rehearse.sh SCENARIO.sh` in the Burrow
  checkout runs a scenario in a throwaway namespace with its own PostgreSQL
  and a stand-in systemd (README, "Rehearsing the installers";
  `deploy/rehearse/portal.sh` is the portal's scenario).

### `install-lib.sh`

```
log MSG / die MSG
burrow_require_root; burrow_require_burrow     # the portal is installed (else die with what to do)
burrow_find_go                                 # prints the go binary (PATH, then /usr/local/go/bin)
burrow_build REPO NAME OUT                     # static build with -X main.build=<git describe>
burrow_packages PKG...                         # apt-get install what is missing (<APP>_SKIP_PACKAGES / BURROW_SKIP_PACKAGES=1 skips)
burrow_system_user NAME COMMENT
burrow_db_schema NAME                          # role NAME (LOGIN, member of burrow_apps) and schema NAME owned by it, in database burrow
burrow_install_binary SRC DST                  # copy-then-rename; the previous one is kept as DST.prev
burrow_install_unit SRC...                     # into /etc/systemd/system, then daemon-reload
burrow_install_env EXAMPLE DST GROUP           # keeps an existing DST; always refreshes DST.example
burrow_register_app CONF [SVG]                 # into /etc/burrow/apps.d; adds user burrow to the app's group (restarting burrow if that is new)
burrow_restart UNIT BINARY                     # restart, wait, and on failure put BINARY.prev back, restart, show the log and exit 1;
                                               # on success, burrow_note_installed for the component whose registry entry has UNIT=UNIT
burrow_note_installed NAME                     # leave the updater installed-NAME (as user burrow), so the Updates page is current;
                                               # nothing under the updater (BURROW_UPDATER=1); never fails the install
```

## 5. The shared front end (`ui/`, served by each app under `_ui/`)

Vanilla ES modules and CSS, no build step. One look for every app: the same
theme tokens, title bar, navigation, grid tables with the pinned header
band, form controls, popovers, menus, chips, dialogs, toasts and editable
reference tables. An app's own files hold only what is its own.

The title bar is the same everywhere, left to right: the Burrow button (a
menu of the installed apps and "Burrow home"), the app's icon and name, its
page navigation, the page's toolbar slot, the app's version, its Settings
gear, and the user menu (the user's name on their colour: "Account…" which
leads to the portal's `#/account`, and "Log out").

`ui/README.md` documents the modules and the page skeleton. In outline:

| File | |
|---|---|
| `css/tokens.css`, `css/base.css` | theme tokens (light and dark); everything shared |
| `js/util.js` | `el`, `svg`, `toast`, `debounce`, `contrastText`, text and number helpers, per-app `localStorage` prefs |
| `js/widgets.js` | `popover`, `menuButton`, `combo`, `multiSelect`, `modal`, ... |
| `js/refedit.js` | editable reference tables |
| `js/icons.js` | the icon set |
| `js/api.js` | `makeReq(appTitle)`: the `fetch` wrapper (JSON, FormData, Blob; errors carry `status`); a 401 sends the browser to the portal's login with `next` set |
| `js/shell.js` | the title bar, the hash router and page lifecycle, the current user (`api/me`), the app list (the portal's `../api/session`, absent in development) |

The portal's own pages are built from the same files.

## 6. Moving an existing app in (Squirrel 0.7 -> 0.8)

Squirrel 0.7 has a database of its own (`squirrel`, tables in `public`,
including its own `Users` and `User_Sessions`), serves HTTPS itself on 8081
and has its own Let's Encrypt renewal. Its 0.8 `deploy/install.sh` finds that
and runs `deploy/migrate-to-burrow.sh` once, as root, with the service
stopped:

1. Dump the old database to `/var/lib/squirrel/backups/` (and leave the old
   database itself untouched: it is the way back).
2. Copy it (`CREATE DATABASE ... TEMPLATE squirrel`), rename the copy's
   `public` schema to `squirrel`, dump that schema and restore it into
   database `burrow` owned by role `squirrel`; drop the copy.
3. In one transaction in `burrow`: match Squirrel's users to `Core.Users` by
   name (case-insensitively) and insert the ones Core does not have, keeping
   colour, virtual flag and password hash (a Core user that already has a
   password keeps it); if Core then has no admin, the lowest-numbered person
   becomes one. Drop `FK_Accounts_Owner_ID` and `FK_User_Prefs_User_ID`,
   rewrite `Accounts.Owner_ID` and `User_Prefs.User_ID` to the Core ids, and
   empty Squirrel's own `Users` and `User_Sessions`.
4. Squirrel's own migration `0015` (run by the service as role `squirrel`
   when it starts) then does the part that is the same on a fresh database:
   it refuses if the schema's own `Users` still has rows, drops the schema's
   `User_Sessions`, `Users` and their trigger function (addressed through
   `current_schema()`, never unqualified), and adds the two foreign keys
   again, now to `Users` as the search path finds it: Core's.
5. Carry the configuration over: a new `/etc/squirrel/squirrel.env` (the old
   one kept as `squirrel.env.pre-burrow`) with the time zone, price URL and
   backup directory; the old `SQUIRREL_API_TOKEN` stored as API token
   `legacy` for app `squirrel` (`burrow token add -stdin`); the
   `squirrel-cert` timer and units removed. Burrow's `deploy/setup-cert.sh`
   adopts an existing `/etc/squirrel/cert.env` and its certificate.

Everyone logs in again (the cookie is the portal's now), with the same
password. Programs using `/api/v1` move from `https://host:8081` to
`https://host/squirrel` and keep their token.

## 7. Packrat 0.3 and Planner 2.0

Both move in the way Squirrel did (sections 4 and 6); what differs is here.
Launcher order is alphabetical: `ORDER=10` Packrat, `20` Planner, `30` Squirrel.

### Packrat (0.2 -> 0.3)

Packrat 0.2 has a database of its own (`packrat`, tables in `public`), plain
HTTP on 8082, no users and no login. In 0.3:

- Flags and environment as Squirrel's, under `PACKRAT_`: `-addr`
  (`unix:/run/packrat/packrat.sock`), `-db` (database `burrow`), `-schema`
  (`packrat`), `-backup-dir` (`off` replaces `-no-backup`), `-static`,
  `-dev-user`, `-version`.
- It has no data of a user's own, so no foreign key to `Users` and nothing to
  merge; it still serves `GET /api/me` and takes its user menu from the
  shared shell. No API tokens (`TOKEN_PATHS` empty).
- `deploy/migrate-to-burrow.sh` moves database `packrat` into schema
  `packrat` of `burrow` as section 6 steps 1 and 2 do, and converts the
  environment file. The old database is left untouched.

### Planner (1.8 -> 2.0)

Planner 1.8 keeps everything in one SQLite file (`/var/lib/planner/planner.db`),
serves plain HTTP on 8080, and has no login: its own `users` table is a list
of names, and each browser (and the Android app) picks one of them as "the
account". In 2.0:

**Users.** The account is the logged-in Burrow user; the picker is gone.
Owner and Assignee are foreign keys to `Core.Users`; every Core user can be
one (virtual users included). What only Planner knows about a user, the chip
label (`short`) and the assignment key (`hotkey`), is in Planner's own
`User_Profiles (User_ID -> Users ON DELETE CASCADE, Short, Hotkey)`; a user
without a row gets the defaults. A user's colour is Core's; when Core has
none, Planner answers with one from its palette, chosen by the user's id (the
server does this, so both clients agree). Adding, renaming, recolouring and
deleting users happens in Burrow.

**Database.** PostgreSQL, schema `planner`, with the conventions of section 1
(the same `Capitalized_Snake_Case`, prefixes and `_UTC` suffixes; dates are
`date`, flags `boolean`, file contents `bytea`). Rows that are only a user's
settings (`User_Prefs`, `User_Profiles`, a user's scratch pad) go with the
user (`ON DELETE CASCADE`); `Items.Owner_ID` and `Assignee_ID` do not, so the
portal refuses to delete a user who still owns or is assigned work.

**API.** The JSON is unchanged, field for field, so that the Android app's
models still decode it, except:

```
GET    /api/me                  {"user": {id, name, color, is_admin}}   (401 for a token)
GET    /api/users               [{id, name, color, short, hotkey, created_at, is_virtual}]   every Core user, color never null
POST   /api/users               405 {"error": "users are managed in Burrow"}
DELETE /api/users/{id}          405, the same
PATCH  /api/users/{id}          short and hotkey only; name or color: 405, the same
/api/users/{id}/prefs, /scratch a session may use only its own id (403); a token any
```

API tokens are accepted on the whole API (`TOKEN_PATHS="/api/"`): that is how
the Android app, which has no browser session, gets in. With a token there
is no user; the phone goes on choosing its account locally from `/api/users`.
`GET /api/events` (server-sent events) is unchanged.

**Android (1.1 -> 1.2).** Setup takes the server's address, which may now
have a path (`https://burrow.example.com/planner`), and an API token, sent as
`Authorization: Bearer` on every request. Users can no longer be added,
renamed, recoloured or deleted from the phone.

**Flags.** `-addr` (`unix:/run/planner/planner.sock`), `-db`, `-schema`
(`planner`), `-backup-dir`, `-static`, `-dev-user`, `-version`, under
`PLANNER_`; and two subcommands for the installer:

```
planner migrate                         bring the schema up to date and exit
planner import-sqlite -from FILE        copy a Planner 1.x SQLite file into the (migrated, empty) schema
```

`import-sqlite` is run once by `deploy/migrate-to-burrow.sh`, as PostgreSQL's
superuser, in one transaction: it matches the file's users to `Core.Users` by
name (case-insensitively) and adds the ones Core lacks, with their colour and
no password (they choose one at their first login); if Core then has no
admin, the lowest-numbered person becomes one; it copies every row under its
old id, users' ids rewritten, and sets the sequences. It prints who became
whom, and refuses a schema that already holds items. The SQLite file is
copied to the backup directory first and is otherwise left where it was: it
is the way back.

## 8. Phones (0.6.0)

Some of the apps have Android apps. They do not log in themselves: the
Burrow app for Android signs the phone in (a device, section 2), and hands
each of them the app token for its own app (section 3, "Proxying"), once
the user has let that app in. What the Burrow app and those apps say to
each other on the phone, and everything else about it, is in
[android.md](android.md); the project is `android/`.

For an app's server this changes nothing (section 4): the phone's requests
come through the portal as the user's. What it does ask is that the phone's
API be behind the portal at all. Planner's is (`TOKEN_PATHS="/api/"`
remains for the API token an older phone app sends); Tracker's phones still
talk to its own port and Magpie's to `magpie serve`, and until those are
served under `/tracker/` and `/magpie/` their Android apps have nothing to
ask Burrow for.
