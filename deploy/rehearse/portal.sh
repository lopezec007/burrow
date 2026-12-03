#!/usr/bin/env bash
# Rehearsal of the portal's own installers (see rehearse.sh): everything
# deploy/ does to a machine, done as root in a throwaway namespace, with a
# check after each step.
#
# Usage:
#   deploy/rehearse/portal.sh            # builds the portal and a stand-in app, then goes in
#   make rehearse                        # the same
#
# What it does, in the namespace:
#   1. deploy/install.sh on a new machine, with /etc/burrow/burrow.env made
#      beforehand (a port of its own, no port 80);
#   2. the first user, logging in, a wrong password;
#   3. a stand-in app (e2e/fakeapp) installed the way an app's installer does
#      it, with install-lib.sh: its user, role and schema, its unit and unix
#      socket, burrow_register_app; then reached through the portal;
#   4. `burrow token add`, and the token on the app's token paths only;
#   5. deploy/install.sh a second time (the upgrade);
#   6. the updater, as burrow-update.service runs it: the portal is asked,
#      through its API, to check and to install; the checkout is a throwaway
#      clone that belongs to an ordinary user, with this working tree as a
#      newer release tag of its origin; then requests that must be refused,
#      and an install from a checkout that is root's own;
#   6b. an install by hand (`git pull && sudo deploy/install.sh`) of a newer
#      release than the last check knew: what the Updates page is told
#      before and after the request the installer leaves for the updater;
#   6c. Update all, twice, of the portal and the stand-in app (given a
#      checkout of its own): the portal first, restarting between the
#      updater's runs, then the app, whose new release does not start (put
#      back); then a portal release that does not build, and the app's that
#      is installed all the same; and a run stopped part-way;
#   6d. release notes: an app release with a CHANGELOG.md entry and a portal
#      release without one (its commit's subject), both in an Update all and
#      what each install brought after it; an oversized changelog of garbage,
#      which fails neither the check nor the install; and one that is a link;
#   7. deploy/uninstall.sh, deploy/install.sh again (nothing lost), and
#      deploy/uninstall.sh --purge (refused while an app is registered, then
#      not confirmed, then done).
#
# Each check prints "ok" or "FAIL"; the exit status is the number of failures.
# REHEARSE_PORT (28101) is the port the portal listens on, on 127.0.0.1.
# Installers and the updater are slow here (each install by the updater, and
# the one by hand, builds the portal): a run takes a few minutes.
set -uo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../.." && pwd)

if [[ -z "${REHEARSAL:-}" ]]; then
    # Outside: build once (the installers are given the binary, so two
    # rehearsals at once do not both build into dist/), then go in.
    go=$(command -v go || echo /usr/local/go/bin/go)
    out=$(mktemp -d)
    trap 'rm -rf "$out"' EXIT
    echo "### building the portal and the stand-in app"
    (cd "$REPO" && CGO_ENABLED=0 "$go" build -ldflags "-X main.build=rehearsal" -o "$out/burrow" . \
        && CGO_ENABLED=0 "$go" build -o "$out/fakeapp" ./e2e/fakeapp) || exit 1
    "$HERE/rehearse.sh" "${BASH_SOURCE[0]}" "$out/burrow" "$out/fakeapp"
    exit $?
fi

BIN=${1:?portal.sh: the portal binary}
FAKE=${2:?portal.sh: the stand-in app binary}
PORT=${REHEARSE_PORT:-28101}
P=https://127.0.0.1:$PORT
JAR=$(mktemp)
PASSWORD='rehearsal-password'
FAILS=0

step() { echo; echo "################ $*"; }
# ck LABEL CMD...: the command must succeed.
ck() {
    local label=$1 out; shift
    if out=$("$@" 2>&1); then echo "ok    $label"; else echo "FAIL  $label${out:+: $(tail -n 3 <<<"$out")}"; FAILS=$((FAILS + 1)); fi
}
# is LABEL GOT WANT
is() { if [[ "$2" == "$3" ]]; then echo "ok    $1"; else echo "FAIL  $1: got '$2', wanted '$3'"; FAILS=$((FAILS + 1)); fi; }
# has LABEL TEXT PATTERN (grep -E)
has() { if grep -Eq -- "$3" <<<"$2"; then echo "ok    $1"; else echo "FAIL  $1: no '$3' in: $(tail -n 3 <<<"$2")"; FAILS=$((FAILS + 1)); fi; }
pg() { runuser -u postgres -- psql -XtA "$@"; }
J() { python3 -c 'import sys, json; d = json.load(sys.stdin); print(eval(sys.argv[1]))' "$1" 2>/dev/null; }
api() { # api METHOD PATH [JSON]: as the logged-in browser
    local method=$1 path=$2 body=${3:-}
    curl -sk -b "$JAR" -c "$JAR" -X "$method" "$P$path" -H "Origin: $P" \
        ${body:+-H 'Content-Type: application/json' -d "$body"}
}
code() { curl -sk -o /dev/null -w '%{http_code}' "$@"; }
mode() { stat -c '%U:%G %a' "$1" 2>/dev/null; }
wait_up() { local _; for _ in $(seq 40); do curl -sk -m 2 "$P/api/version" >/dev/null && return 0; sleep 0.25; done; return 1; }

# ------------------------------------------------------------------ 1. install
step "1. deploy/install.sh on a new machine, the port chosen beforehand"
install -D -m 0640 "$REPO/deploy/burrow.env.example" /etc/burrow/burrow.env
printf 'BURROW_ADDR=127.0.0.1:%s\nBURROW_HTTP_ADDR=off\n' "$PORT" >>/etc/burrow/burrow.env
envsum=$(sha256sum </etc/burrow/burrow.env)
cd "$REPO" && deploy/install.sh "$BIN"; rc=$?
is "install.sh exits 0" "$rc" 0
if [[ $rc != 0 ]]; then journalctl -u burrow -n 30; exit 1; fi
ck "burrow.service is running" systemctl is-active burrow
ck "burrow-update.path is enabled and watching" bash -c 'systemctl is-enabled burrow-update.path && systemctl is-active burrow-update.path'
ck "the portal answers on its port" wait_up
is "what it says it runs" "$(curl -sk "$P/api/version" | J "d['build']")" rehearsal
is "/etc/burrow/burrow.env was kept as made" "$(sha256sum </etc/burrow/burrow.env)" "$envsum"
is "the portal's unit runs as" "$(ps -o user= -p "$(cat /run/fake-systemd/pid/burrow.service)" | tr -d ' ')" burrow
is "/var/lib/burrow" "$(mode /var/lib/burrow)" "root:burrow 750"
is "/var/lib/burrow/update" "$(mode /var/lib/burrow/update)" "root:burrow 750"
is "update/requests is the portal's" "$(mode /var/lib/burrow/update/requests)" "burrow:burrow 700"
is "update/status is root's" "$(mode /var/lib/burrow/update/status)" "root:burrow 750"
is "update/log is root's" "$(mode /var/lib/burrow/update/log)" "root:burrow 750"
# On a server burrow-update.path starts the updater at once; here it waits for step 6.
is "the installer asked the updater to look at what it installed" "$(ls -l /var/lib/burrow/update/requests | awk 'NR > 1 {print $3 ":" $4, $NF}')" "burrow:burrow installed-burrow"
is "the certificate's key is the portal's alone" "$(mode /var/lib/burrow/tls/key.pem)" "burrow:burrow 600"
is "database burrow belongs to role burrow" "$(pg -c "SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = 'burrow'")" burrow
is "schema core belongs to role burrow" "$(pg -d burrow -c "SELECT pg_get_userbyid(nspowner) FROM pg_namespace WHERE nspname = 'core'")" burrow
is "burrow_apps may read the users' names, and not their passwords" \
    "$(pg -d burrow -c "SELECT has_column_privilege('burrow_apps', 'core.users', 'name', 'SELECT') || '/' || has_column_privilege('burrow_apps', 'core.users', 'password_hash', 'SELECT')")" "true/false"

# ------------------------------------------------------------------ 2. users
step "2. the first user, and logging in"
is "a new installation asks for its first user" "$(curl -sk "$P/api/session" | J "d['first_user']")" True
is "first-user makes an admin" "$(api POST /api/auth/first-user "{\"name\":\"Robin\",\"password\":\"$PASSWORD\"}" | J "d['user']['is_admin']")" True
api POST /api/auth/logout >/dev/null
is "logged out" "$(api GET /api/session | J "d['user']")" None
uid=$(curl -sk "$P/api/session" | J "d['users'][0]['id']")
is "a wrong password is refused" "$(code -X POST "$P/api/auth/login" -H "Origin: $P" -H 'Content-Type: application/json' -d "{\"user_id\":$uid,\"password\":\"nope\"}")" 401
is "the right one logs in" "$(api POST /api/auth/login "{\"user_id\":$uid,\"password\":\"$PASSWORD\"}" | J "d['user']['name']")" Robin
has "the session cookie is the portal's, for https only" "$(cat "$JAR")" '#HttpOnly_127\.0\.0\.1.*TRUE.*__Host-burrow-session'
is "a request from another site is refused" "$(code -b "$JAR" -X POST "$P/api/auth/logout" -H 'Origin: https://elsewhere.example')" 403

# ------------------------------------------------------------------ 3. an app
step "3. an app, installed the way its installer would"
(
    set -euo pipefail
    . /usr/local/lib/burrow/install-lib.sh
    burrow_require_root
    burrow_require_burrow
    burrow_system_user fake "stand-in app"
    burrow_db_schema fake
    burrow_install_binary "$FAKE" /usr/local/bin/fakeapp
    w=$(mktemp -d)
    cat >"$w/fake.service" <<'UNIT'
[Unit]
Description=Stand-in app
[Service]
Type=simple
User=fake
Group=fake
ExecStart=/usr/local/bin/fakeapp -addr unix:/run/fake/fake.sock -db postgres:///burrow?host=/var/run/postgresql
RuntimeDirectory=fake
RuntimeDirectoryMode=0750
UMask=0077
[Install]
WantedBy=multi-user.target
UNIT
    cat >"$w/fake.conf" <<'CONF'
NAME=fake
TITLE=Fake
DESCRIPTION="A stand-in app"
SOCKET=/run/fake/fake.sock
UNIT=fake.service
BINARY=/usr/local/bin/fakeapp
TOKEN_PATHS="/api/v1/"
ORDER=10
CONF
    echo "<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 16 16'><rect width='16' height='16' rx='3' fill='#2a7f7a'/></svg>" >"$w/fake.svg"
    burrow_install_unit "$w/fake.service"
    burrow_register_app "$w/fake.conf" "$w/fake.svg"
    burrow_restart fake.service /usr/local/bin/fakeapp
    rm -rf "$w"
); is "the app's installer steps (install-lib.sh) exit 0" "$?" 0
ck "the portal answers again (it was restarted for its new group)" wait_up
has "the app's installer asked the updater to look at the app" "$(ls /var/lib/burrow/update/requests)" '^installed-fake$'
has "user burrow is in the app's group" "$(id -nG burrow)" '(^| )fake( |$)'
is "the app's socket directory" "$(mode /run/fake)" "fake:fake 750"
is "the app's socket" "$(mode /run/fake/fake.sock)" "fake:fake 660"
has "role fake is a member of burrow_apps" "$(pg -c "SELECT pg_has_role('fake', 'burrow_apps', 'MEMBER')")" '^t$'
is "role fake's search path in database burrow" "$(pg -c "SELECT setconfig FROM pg_db_role_setting s JOIN pg_roles r ON r.oid = s.setrole WHERE r.rolname = 'fake'")" "{\"search_path=fake, core\"}"
up=""; for _ in $(seq 30); do up=$(api GET /api/session | J "[a['up'] for a in d['apps'] if a['name'] == 'fake']"); [[ $up == "[True]" ]] && break; sleep 0.3; done
is "the launcher lists the app, and it answers" "$up" "[True]"
is "the app is told who is asking" "$(api GET /fake/api/whoami | J "(d['auth'], d['user_id'], d['prefix'], d['proto'])")" "('session', $uid, '/fake', 'https')"
is "the app reads the user from Core, as its own role" "$(api GET /fake/api/me | J "d['user']['name']")" Robin
is "a forged identity is not passed on" "$(code "$P/fake/api/whoami" -H 'X-Burrow-Auth: session' -H "X-Burrow-User: $uid")" 401
is "without a session, a page leads to the login" "$(code "$P/fake/" -H 'Accept: text/html')" 303
is "the socket is closed to everyone else" "$(runuser -u postgres -- curl -s -o /dev/null -w '%{http_code}' --unix-socket /run/fake/fake.sock http://x/api/whoami -H 'X-Burrow-Auth: session' -H "X-Burrow-User: $uid" 2>/dev/null)" 000

# ------------------------------------------------------------------ 4. tokens
step "4. burrow token add"
token=$(runuser -u burrow -- /usr/local/bin/burrow token add -app fake -name rehearsal 2>&1 | tail -n 1)
ck "a token is printed" test "${#token}" -ge 30
is "the token works on the app's token path" "$(curl -sk "$P/fake/api/v1/ping" -H "Authorization: Bearer $token" | J "(d['auth'], d['token'], d['authorization'])")" "('token', 'rehearsal', '')"
is "and nowhere else in the app" "$(code "$P/fake/api/whoami" -H "Authorization: Bearer $token")" 401
is "nor on the portal's own API" "$(code "$P/api/users" -H "Authorization: Bearer $token")" 401
ck "a token carried over on standard input is stored" bash -c "printf 'carried-over-token-0123456789abcdef' | runuser -u burrow -- /usr/local/bin/burrow token add -app fake -name legacy -stdin"
is "and works" "$(code "$P/fake/api/v1/ping" -H 'Authorization: Bearer carried-over-token-0123456789abcdef')" 200
ck "a second token of the same name is refused" bash -c "! runuser -u burrow -- /usr/local/bin/burrow token add -app fake -name legacy"
is "the tokens page lists both" "$(api GET /api/tokens | J "sorted(t['name'] for t in d)")" "['legacy', 'rehearsal']"

# ------------------------------------------------------------------ 5. upgrade
step "5. deploy/install.sh again: the upgrade"
cp "$BIN" "$BIN.2" && printf '\n' >>"$BIN.2"   # another binary, so there is a previous one to keep
cd "$REPO" && deploy/install.sh "$BIN.2" >/tmp/rehearse-again.log 2>&1
is "install.sh exits 0 the second time" "$?" 0
ck "the portal answers" wait_up
ck "the binary from before is kept" test -x /usr/local/bin/burrow.prev
is "burrow.env was not touched" "$(sha256sum </etc/burrow/burrow.env)" "$envsum"
is "still logged in (sessions are in the database)" "$(api GET /api/session | J "d['user']['name']")" Robin
has "the registry survived" "$(api GET /api/session | J "[a['name'] for a in d['apps']]")" fake
has "the installer said what it kept" "$(cat /tmp/rehearse-again.log)" 'keeping existing /etc/burrow/burrow.env'

# ------------------------------------------------------------------ 6. updates
step "6. the updater, asked by the portal and run as burrow-update.service"
# A checkout that belongs to an ordinary user, as on a server, at the first
# release of an origin in which this working tree is a later one.
useradd --create-home --home-dir /var/lib/dev --shell /bin/bash dev
git=(git -c user.name=rehearsal -c user.email=rehearsal@localhost -c advice.detachedHead=false -c init.defaultBranch=main)
(
    set -e
    "${git[@]}" clone --quiet "$REPO" /var/lib/dev/work
    cd /var/lib/dev/work
    first=$("${git[@]}" tag -l 'v*' --sort=v:refname | head -n 1)
    echo "$first" >/var/lib/dev/first-tag
    # The working tree as it is now, uncommitted changes and new files included.
    "${git[@]}" rm -r --quiet --cached . >/dev/null
    find . -mindepth 1 -maxdepth 1 ! -name .git -exec rm -rf {} +
    (cd "$REPO" && git ls-files -co --exclude-standard -z \
        | while IFS= read -r -d '' f; do [[ -e $f || -L $f ]] && printf '%s\0' "$f"; done \
        | tar --null -T - -cf -) | tar -xf - -C /var/lib/dev/work
    "${git[@]}" add -A
    "${git[@]}" commit --quiet -m "the working tree" --allow-empty
    "${git[@]}" tag v9.9.8
    "${git[@]}" clone --quiet --bare /var/lib/dev/work /var/lib/dev/origin.git
    "${git[@]}" clone --quiet /var/lib/dev/origin.git /var/lib/dev/burrow
    "${git[@]}" -C /var/lib/dev/burrow checkout --quiet --detach "$first"
    # The modules the build needs, from this machine's cache when it has them
    # (the updater's build then needs no network); otherwise go fetches them.
    go=$(command -v go || echo /usr/local/go/bin/go)
    have=$("$go" env GOMODCACHE)/cache/download
    GOMODCACHE=/var/lib/dev/go/pkg/mod GOPROXY="file://$have" GOSUMDB=off GOFLAGS= "$go" mod download >/dev/null 2>&1 \
        || echo "(the module cache was not filled from this machine's: the build will fetch)"
    chown -R dev:dev /var/lib/dev
); is "a checkout owned by an ordinary user, with a newer release upstream" "$?" 0
FIRST=$(cat /var/lib/dev/first-tag 2>/dev/null)
sed -i 's|^REPO=.*|REPO=/var/lib/dev/burrow|' /etc/burrow/burrow.conf

run_updater() { systemctl start burrow-update.service; }
status() { api GET /api/updates | J "[(c['installed'], c['latest'], c['state']) for c in d if c['name'] == '$1'][0]"; }
# status_is NAME WANT: and when it is something else, what the updater said.
status_is() {
    local got; got=$(status "$1")
    is "$1: installed, latest, state" "$got" "$2"
    [[ "$got" == "$2" ]] || { tail -n 15 "/var/lib/burrow/update/log/$1.log" 2>/dev/null | sed 's/^/      | /'; }
}

is "asking for a check is accepted" "$(code -b "$JAR" -X POST "$P/api/updates/check" -H "Origin: $P")" 202
has "the portal left its requests, as its own user" "$(ls -l /var/lib/burrow/update/requests)" 'burrow burrow .* check-burrow'
run_updater; is "the updater exits 0" "$?" 0
is "the requests were taken" "$(ls /var/lib/burrow/update/requests | wc -l)" 0
status_is burrow "('$FIRST', 'v9.9.8', 'idle')"
is "the status file is root's, readable by the portal" "$(mode /var/lib/burrow/update/status/burrow.json)" "root:burrow 640"
has "the app has no checkout: its check fails, and says why" "$(api GET /api/updates | J "[c['message'] for c in d if c['name'] == 'fake'][0]")" 'REPO'
has "git ran as the checkout's owner" "$(stat -c %U /var/lib/dev/burrow/.git/FETCH_HEAD)" '^dev$'

is "installing needs the admin's password" "$(code -b "$JAR" -X POST "$P/api/updates/burrow/install" -H "Origin: $P" -H 'Content-Type: application/json' -d '{"password":"nope"}')" 401
is "nothing was asked for" "$(ls /var/lib/burrow/update/requests | wc -l)" 0
is "with it, the install is accepted" "$(code -b "$JAR" -X POST "$P/api/updates/burrow/install" -H "Origin: $P" -H 'Content-Type: application/json' -d "{\"password\":\"$PASSWORD\"}")" 202
echo "      (building v9.9.8 as user dev: a minute or so)"
run_updater; is "the updater exits 0" "$?" 0
ck "the portal answers again" wait_up
status_is burrow "('v9.9.8', 'v9.9.8', 'idle')"
is "the portal now runs the build of that tag" "$(curl -sk "$P/api/version" | J "d['build']")" v9.9.8
is "an installer the updater runs leaves it no request (it writes the status itself)" "$(ls -A /var/lib/burrow/update/requests | wc -l)" 0
is "the checkout is at the tag" "$(git -c safe.directory='*' -C /var/lib/dev/burrow describe --tags --exact-match 2>&1)" v9.9.8
is "the build is the owner's, not root's" "$(stat -c %U /var/lib/dev/burrow/dist/burrow)" dev
is "nothing in the checkout became root's" "$(find /var/lib/dev/burrow -user root | wc -l)" 0
has "the log can be read through the portal" "$(api GET /api/updates/burrow/log)" 'burrow is at v9\.9\.8'
is "still logged in after the portal replaced itself" "$(api GET /api/session | J "d['user']['name']")" Robin
is "the registry file names the checkout" "$(. /usr/local/lib/burrow/install-lib.sh; burrow_conf_get /etc/burrow/burrow.conf REPO)" /var/lib/dev/burrow
is "installing again finds nothing to do" "$(code -b "$JAR" -X POST "$P/api/updates/burrow/install" -H "Origin: $P" -H 'Content-Type: application/json' -d "{\"password\":\"$PASSWORD\"}"; run_updater; api GET /api/updates | J "[c['message'] for c in d if c['name'] == 'burrow'][0]")" "202already at v9.9.8"

# What the updater must not do.
runuser -u dev -- "${git[@]}" -C /var/lib/dev/work commit --quiet --allow-empty -m "the next release" \
    && runuser -u dev -- git -C /var/lib/dev/work tag v9.9.9 && runuser -u dev -- git -C /var/lib/dev/work push --quiet /var/lib/dev/origin.git v9.9.9
runuser -u dev -- sh -c 'echo "# a local change" >>/var/lib/dev/burrow/Makefile'
runuser -u burrow -- touch /var/lib/burrow/update/requests/install-burrow /var/lib/burrow/update/requests/install-nosuch \
    /var/lib/burrow/update/requests/'check-BAD NAME' /var/lib/burrow/update/requests/bogus
runuser -u burrow -- mkdir /var/lib/burrow/update/requests/install-fake.d
runuser -u burrow -- ln -s /etc/passwd /var/lib/burrow/update/requests/check-link
run_updater
is "every request is removed, whatever it was" "$(ls -A /var/lib/burrow/update/requests | wc -l)" 0
ck "a link among the requests was not followed" test -s /etc/passwd
has "a checkout with local changes is not installed over" "$(api GET /api/updates | J "[(c['state'], c['message']) for c in d if c['name'] == 'burrow'][0]")" "failed.*local changes"
is "and the portal still runs what it ran" "$(curl -sk "$P/api/version" | J "d['build']")" v9.9.8
ck "no status was written for a name that is not registered" bash -c '! ls /var/lib/burrow/update/status | grep -Ev "^(burrow|fake)\.json$"'

# A checkout that is root's own (cloned with sudo). The service has no HOME
# then, and nobody to become who has one. Root's home is moved into the
# scratch for it (the machine's /root is not this root's to write to), with
# the caches the first build left.
runuser -u dev -- git -C /var/lib/dev/burrow checkout --quiet -- Makefile
mkdir -p /var/lib/roothome && cp -a /var/lib/dev/go /var/lib/roothome/ && cp -a /var/lib/dev/.cache /var/lib/roothome/ 2>/dev/null
chown -R root:root /var/lib/roothome /var/lib/dev/burrow /var/lib/dev/origin.git   # the origin too: it is a local path here
sed -i 's|^\(root:[^:]*:[^:]*:[^:]*:[^:]*\):[^:]*:|\1:/var/lib/roothome:|' /etc/passwd
is "installing from a checkout that is root's is accepted" "$(code -b "$JAR" -X POST "$P/api/updates/burrow/install" -H "Origin: $P" -H 'Content-Type: application/json' -d "{\"password\":\"$PASSWORD\"}")" 202
run_updater; is "the updater exits 0" "$?" 0
ck "the portal answers again" wait_up
status_is burrow "('v9.9.9', 'v9.9.9', 'idle')"
is "the portal now runs the build of that tag" "$(curl -sk "$P/api/version" | J "d['build']")" v9.9.9

# ------------------------------------------------------------------ 6b. by hand
step "6b. an install by hand (git pull && sudo deploy/install.sh), not through the Updates page"
# A release whose version is its tag's, as a real one's is, on the branch the
# checkout follows; the checkout pulled up to it, as by `git pull`.
C=/var/lib/dev/burrow
(
    set -e
    cd /var/lib/dev/work
    runuser -u dev -- sed -i 's/^\(\s*Version\s*=\s*\)"[^"]*"/\1"9.9.10"/' main.go
    runuser -u dev -- "${git[@]}" commit --quiet -am "9.9.10"
    runuser -u dev -- "${git[@]}" tag v9.9.10
    "${git[@]}" -c safe.directory='*' push --quiet /var/lib/dev/origin.git HEAD:refs/heads/main v9.9.10
    "${git[@]}" -C "$C" fetch --quiet --tags origin
    "${git[@]}" -C "$C" checkout --quiet -B main origin/main
); is "the checkout is on main, at a release (v9.9.10) the last check did not see" \
    "$(git -C "$C" symbolic-ref --short HEAD 2>&1) $(git -C "$C" describe --tags --exact-match 2>&1)" "main v9.9.10"
echo "      (deploy/install.sh builds v9.9.10 as root: a minute or so)"
(cd "$C" && HOME=/var/lib/roothome deploy/install.sh) >/tmp/rehearse-byhand.log 2>&1
is "deploy/install.sh by hand exits 0" "$?" 0
ck "the portal answers again" wait_up
is "the portal runs what was installed by hand" "$(curl -sk "$P/api/version" | J "d['version']")" 9.9.10
has "the installer said it asked the updater to look again" "$(cat /tmp/rehearse-byhand.log)" 'asked the updater to look at burrow again'
is "and left it the request, as the portal's user" "$(ls -l /var/lib/burrow/update/requests | awk 'NR > 1 {print $3 ":" $4, $NF}')" "burrow:burrow installed-burrow"
# What was shown before 0.3.0: the status is what the last check found,
# older than what runs. The page compared the two as text and offered to
# "Install v9.9.9" (which would have reinstalled v9.9.10, see the README).
is "the status file is still the last check's" "$(J "(d['installed'], d['latest'])" </var/lib/burrow/update/status/burrow.json)" "('v9.9.9', 'v9.9.9')"
row() { api GET /api/updates | J "[(c['running'], c['latest'], c['update'], c['ahead'], c['state']) for c in d if c['name'] == '$1'][0]"; }
is "the portal: newer than the latest known, nothing to install, the updater asked" "$(row burrow)" "('v9.9.10', 'v9.9.9', '', True, 'queued')"
is "an install asked for anyway is refused" "$(code -b "$JAR" -X POST "$P/api/updates/burrow/install" -H "Origin: $P" -H 'Content-Type: application/json' -d "{\"password\":\"$PASSWORD\"}")" 409
is "and asks for nothing" "$(ls /var/lib/burrow/update/requests)" installed-burrow
# What burrow-update.path does on a server as soon as the request is there.
run_updater; is "the updater exits 0" "$?" 0
status_is burrow "('v9.9.10', 'v9.9.10', 'idle')"
is "the portal: up to date, nothing to install" "$(row burrow)" "('v9.9.10', 'v9.9.10', '', False, 'idle')"
is "the status says how it got there" "$(api GET /api/updates | J "[c['message'] for c in d if c['name'] == 'burrow'][0]")" "deploy/install.sh installed v9.9.10"
is "the updater left the checkout where it was (on main)" "$(git -C "$C" symbolic-ref --short HEAD 2>&1)" main
is "the requests were taken" "$(ls -A /var/lib/burrow/update/requests | wc -l)" 0
# An installer that cannot leave its request still installs.
mv /var/lib/burrow/update/requests /var/lib/burrow/update/requests.away
( set -euo pipefail; . /usr/local/lib/burrow/install-lib.sh; burrow_restart burrow.service /usr/local/bin/burrow ) >/tmp/rehearse-norequest.log 2>&1
is "burrow_restart without the update directory exits 0" "$?" 0
mv /var/lib/burrow/update/requests.away /var/lib/burrow/update/requests
ck "the portal answers again" wait_up

# ------------------------------------------------------------------ 6c. update all
step "6c. Update all: the portal and an app, the portal restarting on the way, and failures"
# The app gets a checkout of its own, an ordinary user's: the stand-in app's
# source as the root package of a module with Burrow (this tree) inside it,
# an installer that does what an upgrade repeats of step 3, and a release
# tag, v1.0.0, which is what it runs (its version when no file says another).
F=/var/lib/dev/fake
FW=/var/lib/dev/fake-work
(
    set -e
    mkdir -p "$FW/deploy" "$FW/burrow"
    cp -r "$REPO/e2e/fakeapp/main.go" "$REPO/e2e/fakeapp/static" "$FW/"
    git -c safe.directory='*' -C /var/lib/dev/work archive HEAD | tar -x -C "$FW/burrow"
    { sed 's|^module .*|module fakeapp|' "$FW/burrow/go.mod"
      printf '\nrequire github.com/lopezec007/burrow v0.0.0\n\nreplace github.com/lopezec007/burrow => ./burrow\n'; } >"$FW/go.mod"
    cp "$FW/burrow/go.sum" "$FW/go.sum"
    cat >"$FW/deploy/install.sh" <<'INSTALL'
#!/usr/bin/env bash
# The stand-in app's installer, as an upgrade runs it (step 3 did the rest).
set -euo pipefail
. /usr/local/lib/burrow/install-lib.sh
burrow_require_root
burrow_require_burrow
burrow_install_binary "${1:?the binary to install}" /usr/local/bin/fakeapp
burrow_restart fake.service /usr/local/bin/fakeapp
INSTALL
    chmod +x "$FW/deploy/install.sh"
    chown -R dev:dev "$FW"
    runuser -u dev -- "${git[@]}" -C "$FW" init --quiet
    runuser -u dev -- "${git[@]}" -C "$FW" add -A
    runuser -u dev -- "${git[@]}" -C "$FW" commit --quiet -m "the stand-in app"
    runuser -u dev -- "${git[@]}" -C "$FW" tag v1.0.0
    runuser -u dev -- "${git[@]}" clone --quiet --bare "$FW" /var/lib/dev/fake-origin.git
    runuser -u dev -- "${git[@]}" clone --quiet /var/lib/dev/fake-origin.git "$F"
); is "the app has a checkout of its own, at v1.0.0" "$?/$(git -c safe.directory='*' -C "$F" describe --tags --exact-match 2>&1)" "0/v1.0.0"
echo "REPO=$F" >>/etc/burrow/apps.d/fake.conf
# fake_release TAG SED...: a release of the app (its version, and what SED does), tagged and pushed.
# Its commit's message is MSG, or the tag.
fake_release() {
    local tag=$1; shift
    runuser -u dev -- sed -i -e "s/^\(\s*version := \)\"[^\"]*\"/\1\"${tag#v}\"/" "$@" "$FW/main.go" \
        && runuser -u dev -- "${git[@]}" -C "$FW" commit --quiet -am "${MSG:-$tag}" \
        && runuser -u dev -- "${git[@]}" -C "$FW" tag "$tag" \
        && runuser -u dev -- "${git[@]}" -C "$FW" push --quiet /var/lib/dev/fake-origin.git HEAD:refs/heads/main "$tag"
}
# portal_release TAG [SED...]: the same for the portal (its origin is root's since step 6).
portal_release() {
    local tag=$1; shift
    runuser -u dev -- sed -i -e "s/^\(\s*Version\s*=\s*\)\"[^\"]*\"/\1\"${tag#v}\"/" "$@" /var/lib/dev/work/main.go \
        && runuser -u dev -- "${git[@]}" -C /var/lib/dev/work commit --quiet -am "${MSG:-$tag}" \
        && runuser -u dev -- "${git[@]}" -C /var/lib/dev/work tag "$tag" \
        && "${git[@]}" -c safe.directory='*' -C /var/lib/dev/work push --quiet /var/lib/dev/origin.git HEAD:refs/heads/main "$tag"
}
check_all() { code -b "$JAR" -X POST "$P/api/updates/check" -H "Origin: $P" >/dev/null && run_updater; }
update_all() { # update_all JSON: POST it to Update all, print the status code
    code -b "$JAR" -X POST "$P/api/updates/install-all" -H "Origin: $P" -H 'Content-Type: application/json' -d "$1"
}
requests() { ls -l /var/lib/burrow/update/requests | awk 'NR > 1 {print $3 ":" $4, $NF}' | paste -sd ' '; }
pid() { cat /run/fake-systemd/pid/burrow.service; }

check_all; is "the updater exits 0" "$?" 0
is "the app: v1.0.0 runs, and is the latest" "$(row fake)" "('v1.0.0', 'v1.0.0', '', False, 'idle')"

# A release of each: the portal's is good; the app's new binary does not start.
portal_release v9.9.11; is "the portal's release v9.9.11 is tagged" "$?" 0
fake_release v1.1.0 -e 's|^func main() {$|&\n\tlog.Fatal("v1.1.0 does not start (the rehearsal made it so)")|'
is "the app's release v1.1.0 (which does not start) is tagged" "$?" 0
check_all; is "the updater exits 0" "$?" 0
is "the portal: v9.9.11 to install" "$(row burrow)" "('v9.9.10', 'v9.9.11', 'v9.9.11', False, 'idle')"
is "the app: v1.1.0 to install" "$(row fake)" "('v1.0.0', 'v1.1.0', 'v1.1.0', False, 'idle')"

is "Update all needs the admin's password" "$(update_all '{"password":"nope","names":["burrow","fake"]}')" 401
is "and this site's pages" "$(code -b "$JAR" -X POST "$P/api/updates/install-all" -H 'Origin: https://elsewhere.example' -H 'Content-Type: application/json' -d "{\"password\":\"$PASSWORD\"}")" 403
is "nothing was asked for" "$(requests)" ""
is "with it, Update all of what the page listed is accepted" "$(update_all "{\"password\":\"$PASSWORD\",\"names\":[\"burrow\",\"fake\"]}")" 202
is "an install of each is asked for, as the portal's user" "$(requests)" "burrow:burrow install-burrow burrow:burrow install-fake"
before=$(pid)
echo "      (the updater's first run: the portal, building v9.9.11)"
run_updater; is "the updater's first run exits 0" "$?" 0
ck "the portal answers again" wait_up
ck "it was restarted (a new process)" test "$(pid)" != "$before"
is "it runs v9.9.11" "$(curl -sk "$P/api/version" | J "d['build']")" v9.9.11
is "still logged in" "$(api GET /api/session | J "d['user']['name']")" Robin
is "the portal: up to date" "$(row burrow)" "('v9.9.11', 'v9.9.11', '', False, 'idle')"
is "the app waits for the next run, its request put back as the portal's user" "$(row fake) $(requests)" "('v1.0.0', 'v1.1.0', 'v1.1.0', False, 'queued') burrow:burrow install-fake"
echo "      (the next run, which burrow-update.path starts on a server: the app)"
run_updater; is "the updater's second run exits 0" "$?" 0
is "the app: failed, and still runs v1.0.0, with v1.1.0 still to install" "$(row fake)" "('v1.0.0', 'v1.1.0', 'v1.1.0', False, 'failed')"
has "its status says the previous version is back" "$(api GET /api/updates | J "[c['message'] for c in d if c['name'] == 'fake'][0]")" 'deploy/install.sh of fake v1\.1\.0 failed.*put back'
has "its log, how" "$(api GET /api/updates/fake/log)" 'putting the previous binary back'
is "and it answers through the portal" "$(api GET /fake/api/me | J "d['user']['name']")" Robin
is "the portal is still up to date" "$(row burrow)" "('v9.9.11', 'v9.9.11', '', False, 'idle')"
is "the requests were taken" "$(requests)" ""

# Then a portal release that does not build, and an app release that is good.
portal_release v9.9.12 -e '$a\
func broken() { this is not Go }'
is "the portal's release v9.9.12 (which does not build) is tagged" "$?" 0
fake_release v1.2.0 -e '/v1.1.0 does not start/d'
is "the app's release v1.2.0 is tagged" "$?" 0
check_all; is "the updater exits 0" "$?" 0
is "Update all without names: of each component with a newer release" "$(update_all "{\"password\":\"$PASSWORD\"}")" 202
is "both are asked for" "$(requests)" "burrow:burrow install-burrow burrow:burrow install-fake"
before=$(pid)
run_updater; is "the updater's first run exits 0" "$?" 0
is "the portal: failed, and still runs v9.9.11, untouched" "$(row burrow) $(pid)" "('v9.9.11', 'v9.9.12', 'v9.9.12', False, 'failed') $before"
has "its status says why" "$(api GET /api/updates | J "[c['message'] for c in d if c['name'] == 'burrow'][0]")" '^building burrow v9\.9\.12 failed'
is "the app still goes ahead, in the next run" "$(row fake) $(requests)" "('v1.0.0', 'v1.2.0', 'v1.2.0', False, 'queued') burrow:burrow install-fake"
echo "      (the next run: the app, building v1.2.0)"
run_updater; is "the updater's second run exits 0" "$?" 0
is "the app: v1.2.0 runs" "$(row fake)" "('v1.2.0', 'v1.2.0', '', False, 'idle')"
is "and answers through the portal" "$(api GET /fake/api/me | J "d['user']['name']")" Robin
is "Update all of what has nothing newer is refused" "$(update_all "{\"password\":\"$PASSWORD\",\"names\":[\"fake\"]}")" 409
is "and asks for nothing" "$(requests)" ""

# A run stopped part-way (its time limit, a reboot) left an install "installing":
# the next run, the only one, says that it did not finish.
sed -i 's/"state": "idle"/"state": "installing"/' /var/lib/burrow/update/status/fake.json
runuser -u burrow -- touch /var/lib/burrow/update/requests/check-burrow
run_updater; is "the updater exits 0" "$?" 0
is "the app: failed, not installing for ever" "$(row fake)" "('v1.2.0', 'v1.2.0', '', False, 'failed')"
has "and says why" "$(api GET /api/updates | J "[c['message'] for c in d if c['name'] == 'fake'][0]")" 'the updater was stopped before this install finished'

# ------------------------------------------------------------------ 6d. release notes
step "6d. release notes: from a CHANGELOG.md entry, from a commit's subject, after an install, and garbage"
N=/var/lib/burrow/update/notes
# notes NAME pending|last: the releases the portal would show, "version/source:item|item ...".
notes() {
    api GET "/api/updates/$1/notes" | J "' '.join(r['version'] + '/' + r['source'] + ':' + '|'.join(i for s in r['sections'] for i in s['items']) for r in (d['$2'] or {}).get('releases', []))"
}
# rownotes NAME: (notes, last_from, last_to) of the Updates row.
rownotes() { api GET /api/updates | J "[(c['notes'], c['last_from'], c['last_to']) for c in d if c['name'] == '$1'][0]"; }
is "the notes directory is root's, readable by the portal" "$(mode $N)" "root:burrow 750"
is "each check left notes, root's and readable by the portal" "$(mode $N/burrow.txt) $(mode $N/fake.txt)" "root:burrow 640 root:burrow 640"
# The portal's v9.9.12 (which did not build) is tagged with its version alone, and has no entry.
is "a release that neither a changelog nor its commit tells anything of: no notes" "$(rownotes burrow) [$(notes burrow pending)]" "(False, '', '') []"

# The app's next release has a CHANGELOG.md entry; the portal's mends the build and has none.
runuser -u dev -- tee "$FW/CHANGELOG.md" >/dev/null <<'CHANGELOG'
# Changelog

Prose, which is not shown.

## 1.3.0 (2026-12-02)

### Changed
- Lists can be sorted by date.

### Fixed
- The totals no longer count retired items.

## 1.0.0 (2026-11-01)
- The first release.
CHANGELOG
runuser -u dev -- "${git[@]}" -C "$FW" add CHANGELOG.md
MSG="1.3.0: not shown, the changelog has it" fake_release v1.3.0; is "the app's release v1.3.0, with a CHANGELOG.md entry, is tagged" "$?" 0
MSG="9.9.13: release notes on the Updates page; the build mended" portal_release v9.9.13 -e '/^func broken() { this is not Go }$/d'
is "the portal's release v9.9.13, without an entry, is tagged" "$?" 0
check_all; is "the updater exits 0" "$?" 0
is "the app: notes for its update" "$(rownotes fake)" "(True, '', '')"
is "from its CHANGELOG.md entry, of the releases after what runs" "$(notes fake pending)" "1.3.0/changelog:Lists can be sorted by date.|The totals no longer count retired items."
is "the portal's: from the release commit's subject, the release that says nothing left out" "$(notes burrow pending)" "9.9.13/commit:release notes on the Updates page|the build mended"
is "what Update all confirms: both, from what runs to what it gets" \
    "$(api GET /api/updates/burrow/notes | J "(d['pending']['from'], d['pending']['to'])") $(api GET /api/updates/fake/notes | J "(d['pending']['from'], d['pending']['to'])")" \
    "('v9.9.11', 'v9.9.13') ('v1.2.0', 'v1.3.0')"
is "Update all of both is accepted" "$(update_all "{\"password\":\"$PASSWORD\",\"names\":[\"burrow\",\"fake\"]}")" 202
echo "      (the portal, building v9.9.13; then the app)"
run_updater; is "the updater's first run exits 0" "$?" 0
ck "the portal answers again" wait_up
run_updater; is "the updater's second run exits 0" "$?" 0
is "both run their new release" "$(row burrow) $(row fake)" "('v9.9.13', 'v9.9.13', '', False, 'idle') ('v1.3.0', 'v1.3.0', '', False, 'idle')"
is "each row offers what its update brought, from -> to" "$(rownotes burrow) $(rownotes fake)" "(False, 'v9.9.11', 'v9.9.13') (False, 'v1.2.0', 'v1.3.0')"
is "the portal's last update" "$(notes burrow last)" "9.9.13/commit:release notes on the Updates page|the build mended"
is "the app's last update" "$(notes fake last)" "1.3.0/changelog:Lists can be sorted by date.|The totals no longer count retired items."
is "the last update's notes are root's, readable by the portal" "$(mode $N/fake.last.txt)" "root:burrow 640"
has "the log says what the notes were made of" "$(api GET /api/updates/fake/log)" 'release notes for v1\.2\.0 -> v1\.3\.0: [0-9]+ changelog lines, [0-9]+ release tags'

# A changelog of 1.5 MB of random bytes (control characters, NULs, no UTF-8):
# it fails neither the check nor the install, and is read in part.
runuser -u dev -- sh -c "head -c 1500000 /dev/urandom >'$FW/CHANGELOG.md'; printf '\n## 1.4.0\n- past the part that is read\n' >>'$FW/CHANGELOG.md'"
MSG="1.4.0: survives a changelog of garbage" fake_release v1.4.0; is "the app's release v1.4.0, its changelog garbage, is tagged" "$?" 0
check_all; is "the updater exits 0" "$?" 0
is "the check did not fail" "$(row fake)" "('v1.3.0', 'v1.4.0', 'v1.4.0', False, 'idle')"
has "the log says only a part was read" "$(api GET /api/updates/fake/log)" "CHANGELOG\.md is [0-9]+ bytes; only its first 262144 are read"
ck "the notes file stays small" test "$(stat -c %s $N/fake.txt)" -lt 524288
ck "and holds no control character but the line ends" bash -c "! LC_ALL=C grep -qP '[\x00-\x08\x0b-\x1f\x7f]' $N/fake.txt"
is "nothing in it is an entry: the commit's subject tells it" "$(notes fake pending)" "1.4.0/commit:survives a changelog of garbage"
is "installing it is accepted" "$(code -b "$JAR" -X POST "$P/api/updates/fake/install" -H "Origin: $P" -H 'Content-Type: application/json' -d "{\"password\":\"$PASSWORD\"}")" 202
run_updater; is "the updater exits 0" "$?" 0
is "the install did not fail" "$(row fake)" "('v1.4.0', 'v1.4.0', '', False, 'idle')"
is "and what it brought replaces the last update's notes" "$(rownotes fake) $(notes fake last)" "(False, 'v1.3.0', 'v1.4.0') 1.4.0/commit:survives a changelog of garbage"

# A CHANGELOG.md that is a link: not followed, not read.
runuser -u dev -- ln -sf /etc/passwd "$FW/CHANGELOG.md"
MSG="1.5.0: a link is not a changelog" fake_release v1.5.0; is "the app's release v1.5.0, its changelog a link, is tagged" "$?" 0
check_all; is "the updater exits 0" "$?" 0
is "the check did not fail" "$(row fake)" "('v1.4.0', 'v1.5.0', 'v1.5.0', False, 'idle')"
is "nothing of the link's target was read" "$(grep -c '^c ' $N/fake.txt; grep -c 'root:' $N/fake.txt)" "$(printf '0\n0')"
has "the log says there is no changelog" "$(api GET /api/updates/fake/log)" "v1\.5\.0 has no CHANGELOG\.md"
is "the commit's subject tells it" "$(notes fake pending)" "1.5.0/commit:a link is not a changelog"
is "the notes are for admins only" "$(code "$P/api/updates/fake/notes")" 401

# ------------------------------------------------------------------ 7. uninstall
step "7. deploy/uninstall.sh, install again, and --purge"
cd "$REPO" && deploy/uninstall.sh >/tmp/rehearse-uninstall.log 2>&1
is "uninstall.sh exits 0" "$?" 0
ck "the portal is stopped" bash -c '! systemctl is-active burrow'
ck "its units, binary and scripts are gone" bash -c '! ls /etc/systemd/system/burrow* /usr/local/bin/burrow* /usr/local/lib/burrow 2>/dev/null | grep -q .'
ck "the configuration and the registry are kept" test -f /etc/burrow/burrow.env -a -f /etc/burrow/apps.d/fake.conf
is "the database is kept" "$(pg -c "SELECT count(*) FROM pg_database WHERE datname = 'burrow'")" 1
has "it says what is now unreachable" "$(cat /tmp/rehearse-uninstall.log)" 'Still registered.*fake'

cd "$REPO" && deploy/install.sh "$BIN" >/tmp/rehearse-reinstall.log 2>&1
is "install.sh over what was kept exits 0" "$?" 0
ck "the portal answers" wait_up
is "the user and the session are still there" "$(api GET /api/session | J "d['user']['name']")" Robin
is "the app is reachable again" "$(api GET /fake/api/me | J "d['user']['name']")" Robin
is "the token still works" "$(code "$P/fake/api/v1/ping" -H "Authorization: Bearer $token")" 200

out=$(cd "$REPO" && echo burrow | deploy/uninstall.sh --purge 2>&1); rc=$?
is "--purge is refused while an app is registered" "$rc" 1
has "and says which" "$out" 'still registered: fake'
ck "nothing was touched by the refusal" systemctl is-active burrow

# The app goes first, as its own uninstaller would do it.
systemctl disable --now fake.service >/dev/null 2>&1
rm -f /etc/burrow/apps.d/fake.conf /etc/burrow/apps.d/fake.svg /etc/systemd/system/fake.service /usr/local/bin/fakeapp
out=$(cd "$REPO" && echo burrow | deploy/uninstall.sh --purge 2>&1); rc=$?
is "--purge is refused while an app's schema is in the database" "$rc" 1
has "and says which" "$out" 'schemas of: fake'
pg -d burrow -qc 'DROP SCHEMA fake CASCADE' && pg -qc 'REVOKE ALL ON DATABASE burrow FROM fake' && pg -qc 'DROP ROLE fake'
gpasswd -d burrow fake >/dev/null; userdel fake
is "the app's role and user are gone" "$(pg -c "SELECT count(*) FROM pg_roles WHERE rolname = 'fake'")/$(getent passwd fake | wc -l)" "0/0"

out=$(cd "$REPO" && echo no | deploy/uninstall.sh --purge 2>&1); rc=$?
is "--purge without the confirmation deletes nothing" "$rc/$(pg -c "SELECT count(*) FROM pg_database WHERE datname = 'burrow'")/$(test -d /etc/burrow && echo kept)" "1/1/kept"
out=$(cd "$REPO" && echo burrow | deploy/uninstall.sh --purge 2>&1); rc=$?
is "--purge, confirmed, exits 0" "$rc" 0
is "the database and its roles are gone" "$(pg -c "SELECT (SELECT count(*) FROM pg_database WHERE datname = 'burrow') + (SELECT count(*) FROM pg_roles WHERE rolname IN ('burrow', 'burrow_apps'))")" 0
ck "/etc/burrow and /var/lib/burrow are gone" bash -c '! test -e /etc/burrow -o -e /var/lib/burrow'
ck "the system user is gone" bash -c '! getent passwd burrow'

echo
if [[ $FAILS == 0 ]]; then echo "rehearsal: every check passed"; else echo "rehearsal: $FAILS check(s) FAILED"; fi
rm -f "$JAR" /tmp/rehearse-*.log
exit "$FAILS"
