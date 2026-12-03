# Burrow

The way in to everything on the home server: one portal that the web tools
live behind, and the library they share.

A single Go binary over a PostgreSQL database. It runs directly on the OS as
a systemd service (no container), listens on the standard HTTPS port, logs
people in once for every app, and passes each app's requests on to it over a
unix socket. Each app stays a program of its own, in its own repository,
with its own binary and systemd unit; what it no longer has is a port, a
certificate, a login page or a database of its own. Meant for a local
network or VPN.

Everything is under one host name: the portal at `https://burrow.example.com/`,
Squirrel at `https://burrow.example.com/squirrel/`, and so on.

| Page | What it is |
|---|---|
| **Apps** | The launcher: a tile for each app behind the portal, with the version it runs and whether it answers. |
| **Account** (user menu, in every app) | Your own name and colour, which every app shows you by, your password, and the phones you are signed in on. |
| **Users** (admins) | Everyone who can log in, and the owners that are not people (**Virtual**). They are the users of every app. |
| **API tokens** (admins) | What another program sends instead of logging in: a token for one app, shown once. |
| **Updates** (admins) | What the portal and each app run, the newest release of each, what a newer one changed and fixed, and buttons to check and to install it, or all of them at once. |

Every app has the same title bar: the Burrow button (a menu of the apps and
the way back here), the app's own pages, and at the far right who is logged
in.

How the portal, the library and an app fit together, and what an app has to
do, is in [docs/design.md](docs/design.md); the shared front end is
described in [ui/README.md](ui/README.md).

There is a Burrow app for Android too ([android/](android/README.md)): the
phone signs in there once, and the suite's Android apps (Planner's, to
begin with) get their server and their access from it instead of each being
given an address and an API token. It uses no Google Play Services
(GrapheneOS). A phone signed in that way is listed under **Account**, where
it can be signed out; [docs/android.md](docs/android.md) has the design.

## Install on Debian 13

```bash
git clone git@github.com:lopezec007/burrow.git && cd burrow
sudo deploy/install.sh                # builds with the local Go toolchain (Go 1.26+)
```

or, to build elsewhere and install a prebuilt binary:

```bash
make dist                             # -> dist/burrow (static linux/amd64 binary)
sudo deploy/install.sh dist/burrow    # on the server, from a checkout
```

The script is idempotent (re-run it to upgrade) and:

1. installs `postgresql`, `git` and `ca-certificates` from Debian's
   repositories if they are missing (set `BURROW_SKIP_PACKAGES=1` to skip);
2. creates a system user `burrow`; a PostgreSQL database `burrow` owned by a
   role of the same name, with its schema `Core`; and the role `burrow_apps`,
   which every app's role is made a member of. The portal connects over
   PostgreSQL's local socket by *peer authentication*: the OS user `burrow`
   is let in as the database role `burrow`, so there is no database password
   to keep anywhere;
3. installs `/usr/local/bin/burrow`, the scripts the app installers and the
   updater share (`/usr/local/lib/burrow/`), the systemd units,
   `/etc/burrow/burrow.env`, the app registry `/etc/burrow/apps.d/` and the
   portal's own entry `/etc/burrow/burrow.conf`, which names this checkout
   as the one the Updates page updates;
4. starts the portal on ports 443 and 80, which creates (or upgrades) the
   Core schema on start, and the watcher that runs the updates the portal
   asks for. If the new binary does not start, the previous one
   (`/usr/local/bin/burrow.prev`) is put back.

Then open `https://<server>/` (plain `http://` is redirected there). Unless
you configured a certificate of your own, the browser warns that the
certificate is self-signed: compare its SHA-256 fingerprint with the one the
install script printed (also in the service's log) and accept it; the
exception lasts, since the certificate is kept. On a new installation the
login page asks for your name and a password and makes you the first user,
an admin. Add the others under **Users**.

**Then the apps**, each from its own checkout, with its own installer:

```bash
cd ../squirrel && sudo deploy/install.sh
```

An app's installer needs Burrow to be there (it uses
`/usr/local/lib/burrow/install-lib.sh`), creates the app's schema in the
`burrow` database, and registers the app: it appears on the launcher by
itself, at `https://<server>/<app>/`. See the app's own README; for Squirrel
that includes moving an existing 0.7 installation in.

```bash
systemctl status burrow               # is it running
journalctl -u burrow -f               # logs
sudoedit /etc/burrow/burrow.env       # configuration; then: sudo systemctl restart burrow
ls /etc/burrow/apps.d                 # the apps behind it
sudo deploy/uninstall.sh              # remove the portal (keeps the database; --purge drops it)
```

`uninstall.sh --purge` refuses while an app is still registered or still has
a schema in the database: remove each app first, with its own
`deploy/uninstall.sh --purge`.

### A trusted certificate (Let's Encrypt through Cloudflare)

If you own a domain whose DNS is at Cloudflare, Burrow can have a real
certificate instead of the self-signed one: no browser warning, and programs
using an app's API trust it without being handed a copy. It is issued by
Let's Encrypt with a DNS-01 challenge (a temporary `_acme-challenge` TXT
record made through Cloudflare's API), so the server never has to be
reachable from the internet.

1. In Cloudflare, create an API token from the "Edit zone DNS" template,
   limited to the domain's zone (Zone › Zone › Read and Zone › DNS › Edit).
2. Make the name you will browse to (e.g. `burrow.example.com`) resolve to
   the server's LAN/VPN address: a Cloudflare record set to **DNS only**
   (grey cloud; Cloudflare's proxy cannot reach a private address), or an
   entry in your router's or VPN's own DNS. Some routers refuse public names
   that resolve to private addresses ("DNS rebinding protection"); use the
   local entry then, or allow the domain. One name is all there is to set
   up: every app is a path under it.
3. Run `sudo deploy/setup-cert.sh`. The first run installs
   [lego](https://go-acme.github.io/lego/) (the Let's Encrypt client: the
   official release, pinned and checked against its SHA-256) as
   `/usr/local/lib/burrow/lego`, since Debian's `lego` package is built
   without the Cloudflare provider, and creates `/etc/burrow/cert.env`
   (root only): fill in `CERT_DOMAINS`, `CERT_EMAIL` and `CF_DNS_API_TOKEN`,
   then run it again. It gets the certificate into `/etc/burrow/tls/`, sets
   `BURROW_TLS_CERT` and `BURROW_TLS_KEY`, restarts Burrow once and enables
   `burrow-cert.timer`.

**If Squirrel 0.7 had such a certificate**, there is nothing to fill in: on
its first run `setup-cert.sh` finds `/etc/squirrel/cert.env` and adopts it,
with lego's state in `/var/lib/squirrel-cert` (the Let's Encrypt account and
the certificate issued to it) and the certificate in `/etc/squirrel/tls`,
and says so. A wildcard (`*.example.com`) already covers
`burrow.example.com`; if the certificate named only Squirrel's host, change
`CERT_DOMAINS` in `/etc/burrow/cert.env` and run the script again. When it
has finished it lists the originals, which can then be deleted.

A wildcard (`CERT_DOMAINS="*.example.com"`) is the suggested choice: every
certificate is published in the public Certificate Transparency logs, and a
wildcard keeps the server's own name out of them. `CERT_STAGING=1` tries the
setup against Let's Encrypt's staging service first, which has no meaningful
rate limits but whose certificates browsers do not trust.

Certificates last 90 days. The timer checks daily and renews one with 30 days
or fewer left; Burrow looks at its certificate files once a minute and
serves the new pair as soon as both have been replaced, with no restart (a
pair that does not load is logged and the old one kept). If renewal ever
stops working, Let's Encrypt emails `CERT_EMAIL` before expiry.

```bash
systemctl list-timers burrow-cert     # next renewal check
journalctl -u burrow-cert             # what the last checks did
sudo systemctl start burrow-cert      # check / renew now
```

### Configuration

`/etc/burrow/burrow.env` (see
[deploy/burrow.env.example](deploy/burrow.env.example)):

| Variable | Default | |
|---|---|---|
| `BURROW_ADDR` | `0.0.0.0:443` | Listen address (HTTPS). A plain-HTTP request to it is redirected to `https://`. |
| `BURROW_HTTP_ADDR` | `0.0.0.0:80` | A second, plain-HTTP address whose only answer is a redirect to the HTTPS one, so that typing the server's name without `https://` works. `off` for none. |
| `BURROW_DATABASE_URL` | `postgres:///burrow?host=/var/run/postgresql` | PostgreSQL connection. The apps keep their schemas in this same database, and their installers expect it on this machine. |
| `BURROW_TLS_CERT`, `BURROW_TLS_KEY` | unset | A certificate (PEM, with any intermediates) and its key to serve HTTPS with; both readable by the `burrow` user. Replaced files are served within a minute, without a restart. Unset = a self-signed certificate. See [A trusted certificate](#a-trusted-certificate-lets-encrypt-through-cloudflare). |
| `BURROW_TLS_DIR` | `/var/lib/burrow/tls` | Where the self-signed certificate is made on first start and kept (`cert.pem`, `key.pem`). Delete the files to have a new one made. |
| `BURROW_TLS` | `on` | `off` serves plain HTTP: only behind something else that does the HTTPS (the session cookie is `Secure`, so browsers send it over `https://` or to `localhost` only). |
| `BURROW_BACKUP_DIR` | `/var/lib/burrow/backups` | Where the Core schema is dumped before a schema migration; `off` migrates without a backup. |
| `BURROW_APPS_DIR`, `BURROW_CONF` | `/etc/burrow/apps.d`, `/etc/burrow/burrow.conf` | The app registry and the portal's own entry. For development: the app installers and the updater use these paths as they are. |
| `BURROW_UPDATE_DIR` | `/var/lib/burrow/update` | Where the portal asks for updates and reads how they went. For development: the updater's units watch this path as it is. |

Each has a flag of the same meaning (`burrow -h`); `-schema`
(`BURROW_SCHEMA`, default `core`) and `-static` (`BURROW_STATIC_DIR`) exist
for development.

The apps are not configured here: each has its own environment file
(`/etc/squirrel/squirrel.env`) and its entry in the registry,
`/etc/burrow/apps.d/<name>.conf`, which its installer writes and the portal
reads again whenever it changes (no restart).

### Security

What used to be each app's own business, or was missing (the planner and
Packrat had no login at all), is done here once, for every app.

- **HTTPS.** The portal serves TLS itself (1.2 and up), with your
  certificate (`BURROW_TLS_CERT`/`BURROW_TLS_KEY`) or a self-signed one it
  makes once and keeps under `/var/lib/burrow/tls` (key readable by the
  service only). Plain HTTP, on port 80 or to the HTTPS port, gets a
  redirect to `https://`. With a certificate you supplied, browsers are also
  told to insist on HTTPS from then on (HSTS); never with the self-signed
  one, where that would take away the browser's option to accept it.
- **Logging in.** Every user who is a person logs in with a password of
  their own; users marked **Virtual** (owners that are not people, such as a
  couple's "Joint") cannot, and are not offered on the login page. There are
  no password rules (the login page shows a rough strength meter as advice).
  A user with no password yet chooses one the first time they log in, so
  **until every person has chosen one, anyone who can reach the portal can
  choose it for them**: after adding a user, or resetting someone's password
  (which puts them back in that state), have them log in promptly. Passwords
  are stored as argon2id hashes. Ten wrong passwords from one address within
  ten minutes lock that address out for the rest of the ten minutes, and
  each wrong one is answered after a pause.
- **Sessions.** Logging in gives the browser a cookie
  (`__Host-burrow-session`: `HttpOnly`, `Secure`, `SameSite=Strict`) holding
  a random token; the database keeps only its SHA-256, so sessions survive
  restarts. One login covers the portal and every app, since they are one
  site. A session lasts until **Log out** (the user menu) or 60 days without
  use. Changing your password ends your other sessions and signs your phones
  out; making a user virtual, or resetting their password, ends theirs.
- **Phones.** The Burrow app for Android ([android/](android/README.md))
  signs a phone in with the user's password, over the same limits as the
  login page, and is given a token instead of a cookie; only its SHA-256 is
  kept. That token is the phone's session and opens nothing by itself: it
  can only ask for a token for one app at a time, which the Burrow app
  hands to that app's Android app once the user has allowed it on the
  phone. Such an app token is the user at that one app (the app is told who
  is asking exactly as for a browser) and is refused everywhere else. A
  phone stays signed in until it signs out, is signed out under **Account**
  (which lists your phones), goes 60 days without use, or its user's
  password is changed or reset; its apps' tokens end with it. On the phone
  the tokens are kept encrypted under a key in the phone's keystore.
- **Who can do what.** Everyone who can log in can use every app, and within
  an app everyone can do everything; there are no per-app permissions.
  **Admins** can also manage the users, the API tokens and the updates. The
  first user is an admin, and there is always one: the last admin cannot be
  demoted, made virtual or deleted. Anyone can change their own name, colour
  and password (**Account**).
- **Cross-site requests.** Besides the `SameSite` cookie, a request that
  changes something is refused when the browser says it comes from another
  site (`Sec-Fetch-Site`, `Origin`), uploads included. Other sites cannot
  frame the portal or an app (`X-Frame-Options: DENY`). This is checked
  here for the apps too, before a request reaches them.
- **API tokens.** A program (Magpie, logging trades in Squirrel) cannot log
  in; it sends `Authorization: Bearer <token>`. An admin makes a token on
  the **API tokens** page for one app, where it is shown once (only its
  SHA-256 is kept); it is good only on the paths that app has declared as
  taking one (Squirrel: `/api/v1/`), and the app is told the token's name,
  not a user. Revoking it is deleting it. From a shell:
  `sudo -u burrow burrow token add -app squirrel -name magpie` prints a new
  one.
- **The apps listen on unix sockets, not ports.** An app has no login of its
  own: the portal tells it, in a request header, who is asking, and the app
  believes it. That is only sound if nothing but the portal can talk to the
  app, so an app listens on `/run/<app>/<app>.sock`, in a directory only its
  own user and group can enter, and the `burrow` user is a member of each
  app's group (the app's installer adds it, and restarts the portal the
  first time, since a running process does not gain groups). No other
  program on the server can reach an app or pose as the portal, and the
  portal strips any such header a client sends, as well as its own session
  cookie, before passing a request on. All the apps share one site in the
  browser, though: a script-injection bug in one could act in the others as
  the logged-in user.
- **The Update button runs code as root.** Installing a release runs the
  component's own `deploy/install.sh` as root, as doing it by hand does. So
  **whoever can push a `v*` tag to one of the repositories can run code as
  root on the server**, one click from an admin away. That is why updates
  are for admins only and the Install and Update all buttons ask for the
  admin's own password again. So does everything that would make another admin: adding
  a user as an admin, ticking **Admin** for one, and resetting an admin's
  password (whoever logs in next would choose it). A browser left logged in
  as an admin cannot be turned into a way to root without that password.
  Guard push access to the repositories accordingly. The portal itself runs
  nothing privileged, see [Updates](#updates). The release notes the page
  shows come from the same repositories and are handled as untrusted text:
  read from git objects (never the working tree, never through a link) as
  the checkout's owner, cut short, stripped of control characters, and shown
  as plain text, never as markup or links.
- **The sandbox.** The systemd unit runs the portal as an unprivileged user
  under a tight sandbox: a read-only file system apart from its own three
  directories (the self-signed certificate, the pre-migration dumps, and the
  requests it leaves for the updater), private `/tmp`, and a single
  capability, the one for binding ports below 1024. `/var/lib/burrow` itself
  and where the updater reports are root's, so the portal cannot replace
  what root writes.
- Data is not encrypted by Burrow at rest; it relies on the encrypted disk
  underneath PostgreSQL. The portal makes no outbound connections of its
  own (the updater fetches from the repositories' remote, and the
  certificate renewal talks to Let's Encrypt and Cloudflare). Keeping ports
  443 and 80 to the local network or VPN with the firewall is still wise.

## Updates

The **Updates** page lists the portal and every registered app with the
version it is running, the release its checkout was last installed from and
the newest release the last check found. **Check now** asks the
repositories again (the page does so by itself when it opens on a check
older than ten minutes, or older than a minute when something runs a newer
version than that check found). **Install v0.8.2** is offered only when the
newest release is newer than what the component runs, by version order:
otherwise the row says *Up to date*, or *Newer than latest* ("v0.8.2 is
newer than the latest known release (v0.8.1): check for updates", when it
was installed by hand since the last check).
Install fetches the tags again and installs the newest release there is
then (v0.8.2, or a newer one tagged since the check): the checkout is put on
that tag, built, and its `deploy/install.sh` run, as by hand.
**Update all** does that for every component that has an Install button,
after one confirmation that lists each (component, the version it runs →
the one it gets) and asks for your password; it is greyed out, saying why,
when nothing is newer. When what the page knows is older than ten minutes it
checks first, and lists what that check found. The portal goes first (an
app's new installer may need the portal's new `install-lib.sh`): it
restarts, the page reconnects by itself, and the apps follow one after the
other. If one fails, the others still go ahead; each row says how its own
install went, a failed one keeps running what it ran before, and the line
above the table sums it up at the end. A request shows as
*queued* until the updater picks it up, then *checking* or *installing*,
and ends *idle* or *failed*, with the reason. A release is a git tag of the form
`v1.2.3` (pre-release suffixes are ignored); the newest is the highest by
version order, not the most recent. So releasing is tagging and pushing:

```bash
git tag v0.2.1 && git push origin v0.2.1
```

**What changed and was fixed.** Once a check has found a newer release, the
page says briefly what it brings, every release between what runs and the
newest, newest first: in the Install confirmation, folded under each
component in Update all's, and behind the row's **What's new**. After an
install the row's **What changed** shows what that update brought (v0.4.1 →
v0.5.0) until the next. The notes are each release's entry in the
`CHANGELOG.md` at the root of the component's repository, as of the newest
release tag (this repository's is an example, and docs/design.md, "Release
notes", has the format), so write the entry before tagging:

```markdown
## 0.5.0 (2026-12-02)

### Changed
- One line per change, written for the person using the app.

### Fixed
- One line per fix.
```

A release without an entry is told by its release commit's subject ("0.5.0:
a layout that fills the width; compartments as places" gives two lines), and
the page says so; one with neither shows nothing. At most five releases, six
lines each and 160 characters a line are shown, with "and 3 more" for the
rest. The text is shown as plain text: no formatting, no links.

**How it works.** The portal runs nothing privileged. To ask for work it
creates an empty file `/var/lib/burrow/update/requests/<action>-<name>`
(`check` or `install`; `burrow` or an app's name; the installers leave
`installed-<name>`, see below). `burrow-update.path`
sees it and starts `burrow-update.service`, a root unit of its own that runs
`/usr/local/lib/burrow/update.sh`. That script reads nothing but the names
of the files (which it removes), drops any that is not exactly of that form
or does not name a registered component, and then does one fixed thing in
the checkout the component's registry entry names (`REPO=`, the checkout its
`deploy/install.sh` was last run from):

- *check*: `git fetch --tags`, as the checkout's owner;
- *install*: the same; then, unless the checkout has local changes (it
  refuses), `git checkout --detach <tag>`, a build of `dist/<name>` as the
  checkout's owner, and the checkout's own `deploy/install.sh dist/<name>`
  as root. That is the same installer as by hand: it dumps a schema before
  migrating it, keeps the previous binary and puts it back if the new one
  does not start;
- *installed*: what an installer leaves after every successful run, by hand
  or not (`burrow_restart` in `install-lib.sh`, so an app's unchanged
  `deploy/install.sh` does it too): the tag the checkout is at is recorded
  as installed, then a check. Nothing in the checkout changes. The page is
  then current without anyone pressing **Check now**. (The updater's own
  installs leave none: it writes the status itself.)

Because the updater is a unit of its own, an update of Burrow itself, which
restarts the portal, runs to its end; the page carries on when the portal is
back. When several are asked for (Update all), the portal is installed
first, and one component per run of the updater: the others are put back
as requests, shown *queued*, and `burrow-update.path` starts the updater
again for the next. So each install has the unit's 45 minutes to itself,
and each app's runs the updater the portal's install left. A run that was
stopped part-way (a reboot) leaves its component *failed* rather than
*installing* for ever, at the next run.

**What it needs.**

- The **checkout's owner must be able to fetch from the remote without being
  asked anything**: git and the compiler run as that user, never as root,
  with no terminal. A public repository over HTTPS needs nothing; a private
  one needs a key without a passphrase (a read-only deploy key is enough) or
  a stored credential. Try it as that user: `git fetch --tags` in the
  checkout must finish without a prompt. (A checkout cloned with `sudo` is
  root's: there, and only there, they run as root, with root's home.)
- An **app's build fetches this repository** as a Go module
  (`github.com/lopezec007/burrow`, at the version the app's `go.mod` pins),
  unless it is already in that user's module cache. The updater and the
  installers set `GOPRIVATE=github.com/lopezec007/*`, so Go fetches it with
  git rather than through the public proxy. Go asks git for
  `https://github.com/...`; when the repositories are private and the user
  has an SSH key rather than an HTTPS credential, tell git once, as that
  user, to use it:

  ```bash
  git config --global url."git@github.com:".insteadOf "https://github.com/"
  ```

- **Go** on the server (`go` on `PATH`, or the tarball's
  `/usr/local/go/bin/go`).

**What it leaves.** After an install the checkout sits on the tag, detached
(`git status` says "HEAD detached at v0.2.1"); `git checkout main` goes back
to the branch. The server's checkouts are best left to the updater. Results
are in `/var/lib/burrow/update/status/<name>.json` (what the page shows) and
the whole output of a component's last run in
`/var/lib/burrow/update/log/<name>.log` (the page's **Log** button); a
failed run says why in both. The release notes the updater read (from git:
the newest tag's `CHANGELOG.md` and the release tags' commit subjects, never
the working tree) are in `/var/lib/burrow/update/notes/`; a changelog that
cannot be read, or is too big, is skipped, or read in part, and fails
nothing.

```bash
journalctl -u burrow-update           # what the updater's runs did
sudo cat /var/lib/burrow/update/log/squirrel.log
```

**By hand**, the same thing, for the portal or an app, in its checkout:

```bash
git fetch --tags && git checkout v0.2.1 && sudo deploy/install.sh
```

(or `git pull && sudo deploy/install.sh` to install whatever the branch has).
Either way the installer asks the updater to look again (`installed-<name>`),
so the Updates page shows what is installed and the latest release within
moments. Before 0.3.0 it did not: the page kept the last check's latest
release, compared it with what ran as text, and offered to "Install" that
older tag. Pressing it would not have installed the older tag: the updater
fetches again and takes the newest, which was the release already running,
so it detached the checkout from its branch onto that tag (after which
`git pull` stops working until `git checkout main`), rebuilt it, reran the
installer and restarted the component, for nothing.

## Backup and restore

All state is in the one PostgreSQL database: the portal's users, and every
app's data in a schema of its own. One dump covers everything:

```bash
sudo -u postgres pg_dump -Fc burrow > burrow-$(date +%F).dump
```

and restoring it puts everything back as it was (stop the apps as well as
the portal):

```bash
sudo systemctl stop squirrel burrow
sudo -u postgres dropdb burrow && sudo -u postgres createdb -O burrow burrow
sudo -u postgres pg_restore -d burrow burrow-2026-11-30.dump
sudo systemctl start burrow squirrel
```

The dump names the roles that own things (`burrow`, `burrow_apps`, each
app's), which the installers make; on a new machine install Burrow and the
apps first, then restore. A single app's schema can be dumped and restored
on its own (`pg_dump -n squirrel`; see the app's README), as long as the
users its rows belong to are still in Core.

**Before a migration.** When a new version of Burrow starts on a Core schema
that is behind, it first dumps that schema with `pg_dump` to
`burrow-pre-migration-<UTC time>-v<old schema version>.dump` in
`BURROW_BACKUP_DIR`, and only then migrates. The newest five such dumps are
kept. If the dump cannot be made (no `pg_dump`, the directory is not
writable, the disk is full) the schema is left untouched and the service
stops with the reason in its log; `BURROW_BACKUP_DIR=off` is the way to
migrate anyway. A brand-new, empty schema is not dumped. Each app does the
same for its own schema, into its own directory. These dumps hold one schema
each: the way back from a bad upgrade of the portal is the whole-database
dump above with the previous binary (`/usr/local/bin/burrow.prev`), the
pre-migration dump being what there is when you have no other. The dumps
are as sensitive as the database (password hashes): the directory is
readable by the service user only.

## Adding an app

An app behind Burrow is an ordinary program that:

- serves its pages and API with every URL relative, so it works at `/` on a
  port of its own (development) and under `/<app>/` here;
- listens on a unix socket (`app.Listen`), has no TLS and no login, and
  takes who is asking from the portal (`app.Guard`, `app.From`);
- keeps its tables in a schema of its own in the `burrow` database, reads
  `Users` from Core through its search path (`<app>, core`) and points
  foreign keys at it;
- serves the shared front end under `_ui/` (`web.Mount`, `ui.FS`) and builds
  its pages on it, so it looks and behaves like the others;
- has a `deploy/install.sh` built from `/usr/local/lib/burrow/install-lib.sh`
  that creates its user, role and schema and drops its `<name>.conf` and
  `<name>.svg` into `/etc/burrow/apps.d/`.

It imports this repository as a Go module, pinned in its `go.mod`, so it is
built and tested against one version of the library and the front end and
moves to the next when it chooses to. The contract in full (the headers, the
registry file, the installer functions, the database rules, and how
Squirrel 0.7 was moved in) is [docs/design.md](docs/design.md); the front
end's modules and the page skeleton are in [ui/README.md](ui/README.md).
Squirrel is the worked example.

## Database

PostgreSQL (Debian 13 ships 17), one database, `burrow`:

| Schema | Owner | |
|---|---|---|
| `Core` | role `burrow` | The portal's: `Users`, `User_Sessions`, `API_Tokens`. |
| `squirrel`, ... | the app's role | One per app, named after it; made by the app's installer. |

The Core schema is
[core/migrations/0001_schema.sql](core/migrations/0001_schema.sql). The
portal applies every migration not yet recorded in the schema's
`Schema_Migrations` when it starts, in number order, after
[backing the schema up](#backup-and-restore); schema changes are always new
numbered files, never edits. Each app's schema has its own
`Schema_Migrations` and is migrated by the app, the same way (the runner is
this repository's `db` package).

- **Users are the portal's, and every app's.** `Users` holds a name (unique),
  an optional colour, `Is_Virtual` (an owner that is not a person: no
  password, cannot log in), `Is_Admin` and the argon2id `Password_Hash`
  (null = not chosen yet). Apps point foreign keys at `Users (ID)`
  (Squirrel's `Accounts.Owner_ID`), which is why a user that an app's rows
  belong to cannot be deleted: the portal says so, and the user has to be
  taken off those rows in the app first.
- **What the apps may see.** Every app's role is a member of `burrow_apps`,
  which may use the schema and, on `Users`, read `ID`, `Name`, `Color`,
  `Is_Virtual` and `Is_Admin` and reference `ID`. Password hashes, sessions
  and tokens are out of an app's reach, and it cannot change a user: users
  are managed in the portal only.
- **Search path.** An app's sessions run with `search_path = <app>, core`,
  so its SQL is unqualified: its own tables are found first, `Users` is
  Core's. In psql: `sudo -u squirrel psql burrow` has that search path
  already (the installer sets it as the role's default in this database);
  as `postgres`, `SET search_path = squirrel, core;` or write
  `squirrel.ledger`, `core.users`.
- **Identifier case.** As in the apps, the DDL is written
  `Capitalized_Snake_Case` (`Core`, `User_Sessions`, `PK_Users`) but
  unquoted, and PostgreSQL folds unquoted identifiers to lower case: psql
  lists the schema as `core` and the table as `user_sessions`, and
  `SELECT Name FROM Core.Users` works as written.
- **`*_UTC` columns** are `timestamp(0)` holding UTC wall time.
- **`User_Sessions`** holds the SHA-256 of a browser's cookie token; a row
  is deleted on logout, with its user, or once unused for 60 days.
  **`API_Tokens`** holds one row per token: the app it is for, a name unique
  within the app, the token's SHA-256, and when it was made and last used.

## Development

Needs Go 1.26+, a local PostgreSQL, and Node.js for the browser tests.

Scratch databases (the devtool only touches one whose name ends in `_dev` or
`_e2e`):

```bash
sudo -u postgres createuser --createdb $USER
createdb burrow_dev && createdb burrow_test && createdb burrow_e2e
```

```bash
make build        # ./burrow
make demo         # wipe the dev database's Core schema and add made-up users
make run          # serve https://127.0.0.1:8443 from the dev database, pages straight from static/

export BURROW_TEST_DATABASE_URL='postgres:///burrow_test?host=/var/run/postgresql'
make test         # go vet + go test; the database tests skip without the variable

export BURROW_E2E_DATABASE_URL='postgres:///burrow_e2e?host=/var/run/postgresql'
make e2e          # Playwright, in Chromium and Firefox (first time also: cd e2e && npx playwright install chromium firefox)
make rehearse     # the installers, updater and uninstaller as root in a throwaway namespace (see below)

make android      # the Android app's debug APK; android-test, android-release, android-install (android/README.md)

make dist         # static linux/amd64 binary in dist/
make install      # install as a systemd service on this host (root; see Install)
```

The demo users are Alex (an admin, whose password is `alex`), Jordan (a
person with no password yet) and Joint (virtual). `make run` needs no root:
it listens on a high port with a self-signed certificate, without the port-80
redirect and without an updater (an update asked for under Updates just
waits), and keeps what a server has under `/etc/burrow` and `/var/lib/burrow`
in `dev/`. `dev/apps.d` is its registry: an app run by hand on a unix socket
appears on the launcher once a `<name>.conf` naming its `SOCKET` is in it
(`e2e/serve.js` sets up exactly that for the tests). An app on its own does
not need the portal at all: Squirrel's `make run` serves it on a port of its
own as one fixed user.

The database tests each work in a throwaway pair of schemas, so they run in
parallel against one database. The browser tests build the portal and a
stand-in app (`e2e/fakeapp`), and run them as on a server: the portal over
HTTPS on a random port, the app on a unix socket behind it, and a stand-in
for the updater answering the portal's request files. They run in Chromium
and in Firefox, and since the tests build on each other (the first one makes
the first user), each browser gets an installation of its own: its port, its
directory, and its Core schema (`core`, `core_firefox`) in the one database.
`npx playwright test --project=firefox` in `e2e/` runs one browser and starts
only its installation.

### Rehearsing the installers

`deploy/` runs as root and the tests above do not: `make rehearse` is what
covers it. `deploy/rehearse/rehearse.sh SCENARIO.sh` runs a script as uid 0
of a private user, mount and pid namespace in which `/etc`, `/usr/local`,
`/var/lib` and `/run` are scratch copies, PostgreSQL is a throwaway cluster
with peer authentication like Debian's, and `systemctl`, `journalctl` and
`apt-get` are stand-ins (`deploy/rehearse/stubs/`). The real scripts run
unchanged in it: `useradd`, `runuser`, file owners and modes, database roles
and unix-socket groups behave as on a server, and nothing of this machine is
touched. No root is needed, only unprivileged user namespaces with a subuid
range (the `uidmap` package) and PostgreSQL's binaries.

`deploy/rehearse/portal.sh` (what `make rehearse` runs) is the portal's
scenario: a fresh install on `127.0.0.1:28101`, the first user and logging
in, a stand-in app installed with `install-lib.sh` and reached through the
portal, `burrow token add`, a second `install.sh`, the updater run as
`burrow-update.service` runs it (a check and an install asked for through
the portal's API, against a throwaway clone owned by an ordinary user in
which the working tree is a newer tag; then requests it must refuse), an
install by hand of a release the last check did not see (what the Updates
API says before and after the updater answers the installer's request),
Update all of the portal and the stand-in app (given a checkout of its own):
the portal restarting between the updater's runs, an app release that does
not start and is put back, a portal release that does not build while the
app's is installed all the same, and a run stopped part-way; release notes
(a release with a CHANGELOG.md entry, one without, both components' in an
Update all, and an oversized changelog of garbage that fails nothing); and
`uninstall.sh` without and with `--purge`. It prints `ok` or `FAIL` per
check and exits non-zero on any failure. `REHEARSE_PORT` moves it to another
port.

What is not real in there: systemd itself (the stand-in starts a unit's
`ExecStart` as its user with its environment and directories: no sandboxing,
no path or timer units firing, so the scenario starts the updater's service
itself), the packages, and the network namespace, which is the machine's. An
app's installer is rehearsed the same way, with a scenario of its own that
installs Burrow first.

Working on an app and the library together: the app's `go.mod` pins a
released version of this module; a `go.work` in the app's checkout
(`go work init . ../burrow`, ignored by git) builds it against the checkout
beside it instead.

The version and its date live at the top of `main.go`; bump them when
cutting a release, add its entry to `CHANGELOG.md`, and tag it
`v<version>`: the tag is what the Updates page installs (and whose
changelog it shows) and what an app's `go.mod` names.

Layout:

```
main.go                     the portal: flags, Core migrations on start, HTTPS, `burrow token add`
internal/portal/server/     the portal's HTTP side: its API (logging in, users, tokens, updates) and the reverse proxy
internal/portal/store/      data access to the Core schema: users, passwords, sessions, API tokens
internal/portal/registry/   the app registry (/etc/burrow/apps.d)
internal/portal/updates/    asking the updater for work and reading back what came of it, release notes included
internal/tlsserve/          the HTTPS certificate (given or self-signed) and the listener that redirects plain HTTP
static/                     the portal's own pages (login, Apps, Account, Users, API tokens, Updates)

The library the apps import:
app/                        an app's side of the portal: the socket listener, who is asking, serving
core/                       the Core schema's migrations, and reading its users
db/                         connection pool, migration runner, pre-migration backup
testdb/                     throwaway schemas for tests
web/                        static file serving (ETags, gzip, hashed URLs cached for good) and gzip for an API
ui/                         the shared front end: theme, title bar and router, widgets, editable tables

deploy/                     install and uninstall scripts, install-lib.sh (shared with the apps' installers), the systemd
                            units, the updater (update.sh, burrow-update.*), Let's Encrypt setup and renewal
                            (setup-cert.sh, burrow-cert.*)
deploy/rehearse/            the installers run as root in a throwaway namespace (rehearse.sh), and the portal's scenario
cmd/devtool/                reset / fill scratch databases (`devtool reset|demo DSN [SCHEMA]`)
e2e/                        Playwright tests (Chromium and Firefox), with a stand-in app
docs/design.md              how it fits together, and the contract with an app
CHANGELOG.md                what each release changed and fixed (shown by the Updates page)
```
