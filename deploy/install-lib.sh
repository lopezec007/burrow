# Shell functions shared by the installers of Burrow and of the apps behind
# it. Not a script: source it.
#
#   . /usr/local/lib/burrow/install-lib.sh      # an app's deploy/install.sh
#   . "$DEPLOY_DIR/install-lib.sh"              # Burrow's own, from its checkout
#
# deploy/install.sh of Burrow installs this file to /usr/local/lib/burrow/, so
# an app's installer finding it there is also how it knows the portal is
# installed. Everything here targets Debian 13 with systemd and a PostgreSQL
# on the local socket, and is idempotent: an installer is re-run to upgrade.
#
#   log MSG / warn MSG / die MSG
#   burrow_require_root [ARGS...]     burrow_require_burrow
#   burrow_find_go                    burrow_build REPO NAME OUT
#   burrow_packages PKG...            burrow_system_user NAME COMMENT
#   burrow_db_schema NAME             burrow_install_binary SRC DST
#   burrow_install_unit SRC...        burrow_install_env EXAMPLE DST GROUP
#   burrow_register_app CONF [SVG]    burrow_restart UNIT BINARY
#
# and the smaller pieces they are made of: burrow_conf_get, burrow_env_get,
# burrow_as_owner, burrow_pg, burrow_pg_ready, burrow_valid_name,
# burrow_note_installed.
#
# The functions use `die` for errors, so the sourcing script should run under
# `set -euo pipefail`.

# Bumped when a function changes in a way an app's installer has to know about.
# shellcheck disable=SC2034  # read by the scripts that source this file
BURROW_LIB_VERSION=1

BURROW_USER=burrow
BURROW_DB=burrow
BURROW_APPS_ROLE=burrow_apps
BURROW_BIN=/usr/local/bin/burrow
BURROW_LIB_DIR=/usr/local/lib/burrow
BURROW_ETC=/etc/burrow
BURROW_APPS_DIR=$BURROW_ETC/apps.d
BURROW_UNIT_DIR=/etc/systemd/system
BURROW_UPDATE_DIR=/var/lib/burrow/update

# The private module path the apps import Burrow's library by: fetched with
# git, not through the public module proxy.
BURROW_GOPRIVATE='github.com/lopezec007/*'

# An app's name, as the portal accepts it (docs/design.md), and the names it
# keeps for its own top-level paths.
BURROW_NAME_RE='^[a-z][a-z0-9-]{0,30}$'
BURROW_RESERVED_NAMES=(api _ui css js img static burrow login logout favicon.ico robots.txt)

_burrow_script() { basename "${BASH_SOURCE[-1]:-$0}"; }

log()  { echo "==> $*"; }
warn() { echo "$(_burrow_script): warning: $*" >&2; }
die()  { echo "$(_burrow_script): $*" >&2; exit 1; }

# burrow_require_root [ARGS...]: stop unless root; ARGS are the script's own,
# for the hint.
burrow_require_root() {
    [[ $EUID -eq 0 ]] || die "must be run as root (try: sudo $0 $*)"
    command -v systemctl >/dev/null || die "systemctl not found; this script targets systemd (Debian 13)"
    [[ -f /etc/debian_version ]] || warn "not a Debian system; continuing anyway"
}

# burrow_require_burrow: stop unless the portal is installed on this machine.
burrow_require_burrow() {
    local missing=()
    [[ -x "$BURROW_BIN" ]] || missing+=("$BURROW_BIN")
    [[ -d "$BURROW_APPS_DIR" ]] || missing+=("$BURROW_APPS_DIR")
    [[ -f "$BURROW_UNIT_DIR/burrow.service" ]] || missing+=("burrow.service")
    getent passwd "$BURROW_USER" >/dev/null || missing+=("the system user $BURROW_USER")
    if [[ ${#missing[@]} -gt 0 ]]; then
        die "Burrow, the portal this app runs behind, is not (completely) installed: missing ${missing[*]}.
Install it first, from a checkout of the burrow repository: sudo deploy/install.sh"
    fi
}

# burrow_valid_name NAME: is NAME a name an app may have?
burrow_valid_name() {
    local name=$1 r
    [[ "$name" =~ $BURROW_NAME_RE ]] || return 1
    for r in "${BURROW_RESERVED_NAMES[@]}"; do
        [[ "$name" != "$r" ]] || return 1
    done
    return 0
}

# burrow_conf_get FILE KEY: print KEY's value from a registry file
# (KEY=VALUE lines, # comments, optional double quotes; the last one wins).
# The file is parsed, never executed. Prints nothing when KEY is not set.
burrow_conf_get() {
    local file=$1 key=$2 line value=""
    [[ -f "$file" ]] || return 0
    while IFS= read -r line || [[ -n "$line" ]]; do
        line=${line%$'\r'}
        [[ "$line" =~ ^[[:space:]]*"$key"[[:space:]]*=(.*)$ ]] || continue
        value=${BASH_REMATCH[1]}
        value="${value#"${value%%[![:space:]]*}"}"
        if [[ "$value" == \"* ]]; then
            # Quoted: up to the closing quote (a # inside it is not a comment).
            value=${value#\"}
            value=${value%%\"*}
        else
            value=${value%%[[:space:]]#*}
            value="${value%"${value##*[![:space:]]}"}"
        fi
    done <"$file"
    printf '%s' "$value"
}

# burrow_env_get FILE KEY: print KEY's value from a systemd environment file
# (the last uncommented KEY= line, quotes removed). Nothing when unset.
burrow_env_get() {
    local file=$1 key=$2
    [[ -f "$file" ]] || return 0
    grep -E "^[[:space:]]*$key=" "$file" 2>/dev/null | tail -n1 | cut -d= -f2- | tr -d '"'"'" || true
}

# burrow_as_owner DIR CMD...: run CMD as the user who owns DIR, with that
# user's home (their Go caches and git credentials). Used for everything done
# inside a checkout, so root never runs git or the compiler there and never
# leaves root-owned files behind in it. Run directly when not root, or when
# root owns DIR; with a home even then: systemd gives a service that runs as
# root none (the updater), and without one the compiler has no caches and
# git no configuration.
burrow_as_owner() {
    local dir=$1 owner home
    shift
    owner=$(stat -c %U "$dir") || die "cannot tell who owns $dir"
    if [[ $EUID -ne 0 || "$owner" == root || "$owner" == UNKNOWN ]]; then
        if [[ -z "${HOME:-}" ]]; then
            home=$(getent passwd "$(id -u)" | cut -d: -f6)
            env HOME="${home:-/nonexistent}" "$@"
            return
        fi
        "$@"
        return
    fi
    home=$(getent passwd "$owner" | cut -d: -f6)
    runuser -u "$owner" -- env HOME="${home:-/nonexistent}" USER="$owner" LOGNAME="$owner" "$@"
}

# burrow_find_go: print the go binary: the one on PATH, else where the Go
# tarball installs (sudo and systemd both leave /usr/local/go/bin off PATH).
burrow_find_go() {
    local go
    go=$(command -v go || true)
    if [[ -z "$go" && -x /usr/local/go/bin/go ]]; then go=/usr/local/go/bin/go; fi
    [[ -n "$go" ]] || return 1
    printf '%s\n' "$go"
}

# burrow_build REPO NAME OUT: build the checkout REPO into the static binary
# OUT, stamped with `git describe` as main.build. The compiler runs as the
# checkout's owner and leaves its result in REPO/dist/NAME.
burrow_build() {
    local repo=$1 name=$2 out=$3 go version built
    go=$(burrow_find_go) || die "go not found; either install Go (https://go.dev/dl) or build elsewhere with 'make dist' and pass the binary: $0 dist/$name"
    version=$(burrow_as_owner "$repo" git -C "$repo" describe --tags --match 'v*' --always --dirty 2>/dev/null || echo dev)
    built=$repo/dist/$name
    log "building $name $version with $("$go" version | cut -d' ' -f3-)"
    burrow_as_owner "$repo" mkdir -p "$repo/dist"
    # -buildvcs=false: the version is stamped above; the compiler need not ask git again.
    (cd "$repo" && burrow_as_owner "$repo" env CGO_ENABLED=0 GOPRIVATE="$BURROW_GOPRIVATE" GOFLAGS=-mod=readonly \
        "$go" build -trimpath -buildvcs=false -ldflags "-s -w -X main.build=$version" -o "$built" .) \
        || die "building $name failed (if it could not fetch github.com/lopezec007/burrow: the checkout's owner needs read access to that repository over git)"
    if [[ "$(readlink -f "$out")" != "$(readlink -f "$built")" ]]; then
        install -m 0755 "$built" "$out"
    fi
}

# burrow_packages PKG...: apt-get install the ones that are missing.
# BURROW_SKIP_PACKAGES=1 skips it (an app's installer maps its own
# <APP>_SKIP_PACKAGES onto that).
burrow_packages() {
    local pkg missing=()
    if [[ -n "${BURROW_SKIP_PACKAGES:-}" ]]; then
        log "not installing packages (skipped by request): $*"
        return 0
    fi
    for pkg in "$@"; do
        dpkg-query -W -f='${Status}' "$pkg" 2>/dev/null | grep -q 'install ok installed' || missing+=("$pkg")
    done
    if [[ ${#missing[@]} -eq 0 ]]; then
        log "packages already installed: $*"
        return 0
    fi
    log "installing packages: ${missing[*]}"
    apt-get update
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends "${missing[@]}"
}

# burrow_system_user NAME COMMENT: a system user and group NAME with no home
# and no shell.
burrow_system_user() {
    local name=$1 comment=${2:-$1 service}
    if getent passwd "$name" >/dev/null; then
        log "system user $name already exists"
    else
        log "creating system user $name"
        useradd --system --user-group --home-dir /nonexistent --no-create-home \
            --shell /usr/sbin/nologin --comment "$comment" "$name"
    fi
}

# burrow_pg ARGS...: psql as the postgres superuser over the local socket,
# stopping at the first error, printing bare values.
burrow_pg() { runuser -u postgres -- psql -X -v ON_ERROR_STOP=1 -tA "$@"; }

# burrow_pg_ready: start the local PostgreSQL and wait until it answers.
burrow_pg_ready() {
    command -v psql >/dev/null || die "psql not found: install PostgreSQL (apt install postgresql)"
    systemctl start postgresql.service
    # A fresh install takes a moment to accept connections.
    local _
    for _ in $(seq 1 30); do
        runuser -u postgres -- psql -X -tAc 'SELECT 1' >/dev/null 2>&1 && return 0
        sleep 1
    done
    die "cannot connect to PostgreSQL as the postgres user"
}

# burrow_db_schema NAME: in database burrow, the role NAME (it logs in over
# the local socket by peer authentication, as the system user of that name,
# and is a member of burrow_apps, which is what lets it read Core.Users) and
# the schema NAME owned by it. The role's sessions in this database default
# to the search path the app uses, so `sudo -u NAME psql burrow` sees what
# the app sees.
burrow_db_schema() {
    local name=$1
    burrow_valid_name "$name" || die "burrow_db_schema: '$name' is not a valid app name"
    [[ "$name" != core && "$name" != public && "$name" != "$BURROW_USER" && "$name" != "$BURROW_APPS_ROLE" ]] \
        || die "burrow_db_schema: '$name' is a name Burrow keeps for itself"
    burrow_pg_ready
    [[ $(burrow_pg -c "SELECT 1 FROM pg_database WHERE datname = '$BURROW_DB'") == 1 ]] \
        || die "database $BURROW_DB does not exist on this machine: install Burrow first (its deploy/install.sh creates it)"
    [[ $(burrow_pg -c "SELECT 1 FROM pg_roles WHERE rolname = '$BURROW_APPS_ROLE'") == 1 ]] \
        || die "database role $BURROW_APPS_ROLE does not exist: re-run Burrow's deploy/install.sh"

    if [[ $(burrow_pg -c "SELECT 1 FROM pg_roles WHERE rolname = '$name'") == 1 ]]; then
        log "database role $name already exists"
    else
        log "creating database role $name"
        burrow_pg -c "CREATE ROLE $name LOGIN"
    fi
    burrow_pg -c "GRANT $BURROW_APPS_ROLE TO $name" >/dev/null
    burrow_pg -c "GRANT CONNECT ON DATABASE $BURROW_DB TO $name" >/dev/null
    burrow_pg -c "ALTER ROLE $name IN DATABASE $BURROW_DB SET search_path = $name, core" >/dev/null

    if [[ $(burrow_pg -d "$BURROW_DB" -c "SELECT 1 FROM pg_namespace WHERE nspname = '$name'") == 1 ]]; then
        log "schema $name already exists in database $BURROW_DB"
    else
        log "creating schema $name in database $BURROW_DB (owner $name)"
        burrow_pg -d "$BURROW_DB" -c "CREATE SCHEMA $name AUTHORIZATION $name"
    fi
}

# burrow_install_binary SRC DST: install SRC as DST by copy-then-rename, so a
# running service is never left with a half-written or "text file busy"
# binary. The binary DST was before is kept as DST.prev (burrow_restart puts
# it back if the new one does not start).
burrow_install_binary() {
    local src=$1 dst=$2
    [[ -x "$src" ]] || die "binary not found or not executable: $src"
    if [[ -f "$dst" ]] && ! cmp -s "$src" "$dst"; then
        cp -pf "$dst" "$dst.prev.tmp"
        mv -f "$dst.prev.tmp" "$dst.prev"
    fi
    log "installing binary to $dst ($("$src" -version 2>/dev/null || echo "version unknown"))"
    install -m 0755 "$src" "$dst.tmp"
    mv -f "$dst.tmp" "$dst"
}

# burrow_install_unit SRC...: systemd unit files into /etc/systemd/system.
burrow_install_unit() {
    local src
    for src in "$@"; do
        [[ -f "$src" ]] || die "unit file not found: $src"
        log "installing unit $BURROW_UNIT_DIR/$(basename "$src")"
        install -m 0644 "$src" "$BURROW_UNIT_DIR/$(basename "$src")"
    done
    systemctl daemon-reload
}

# burrow_install_env EXAMPLE DST GROUP: the service's environment file. An
# existing DST is never touched; a current copy of the example is always put
# beside it as DST.example. The file may hold secrets, so only root and
# GROUP (the service's) can read it.
burrow_install_env() {
    local example=$1 dst=$2 group=$3 dir
    [[ -f "$example" ]] || die "example environment file not found: $example"
    dir=$(dirname "$dst")
    install -d -m 0755 "$dir"
    install -m 0644 "$example" "$dst.example"
    if [[ -f "$dst" ]]; then
        log "keeping existing $dst"
    else
        log "creating $dst from the example"
        install -m 0640 -o root -g "$group" "$example" "$dst"
    fi
}

# burrow_register_app CONF [SVG]: put an app in the portal's registry. CONF
# is the app's registry file (NAME.conf, see docs/design.md), SVG its icon.
# The portal reads the registry again by itself when a file in it changes.
#
# The user burrow is added to the app's group (named like the app), which is
# what lets the portal, and nothing else, connect to the app's socket. A
# running process does not pick up a new group, so the portal is restarted
# when the membership is new.
burrow_register_app() {
    local conf=$1 svg=${2:-} name key
    [[ -f "$conf" ]] || die "registry file not found: $conf"
    name=$(basename "$conf" .conf)
    burrow_valid_name "$name" || die "'$name' (from $(basename "$conf")) is not a name an app can have behind Burrow"
    [[ "$(burrow_conf_get "$conf" NAME)" == "$name" ]] || die "$conf: NAME must be $name, the file's base name"
    for key in TITLE SOCKET UNIT BINARY; do
        [[ -n "$(burrow_conf_get "$conf" "$key")" ]] || die "$conf: $key is not set"
    done
    getent group "$name" >/dev/null || die "group $name does not exist (burrow_system_user $name creates it)"

    install -d -m 0755 "$BURROW_APPS_DIR"
    log "registering $name with Burrow ($BURROW_APPS_DIR/$name.conf)"
    if [[ -n "$svg" ]]; then
        [[ -f "$svg" ]] || die "icon not found: $svg"
        install -m 0644 "$svg" "$BURROW_APPS_DIR/.$name.svg.tmp"
        mv -f "$BURROW_APPS_DIR/.$name.svg.tmp" "$BURROW_APPS_DIR/$name.svg"
    fi
    # Renamed into place, so the portal never reads half a file.
    install -m 0644 "$conf" "$BURROW_APPS_DIR/.$name.conf.tmp"
    mv -f "$BURROW_APPS_DIR/.$name.conf.tmp" "$BURROW_APPS_DIR/$name.conf"

    if id -nG "$BURROW_USER" | tr ' ' '\n' | grep -qx "$name"; then
        return 0
    fi
    log "adding user $BURROW_USER to group $name (so the portal can reach $name's socket)"
    usermod -aG "$name" "$BURROW_USER"
    if systemctl is-active --quiet burrow.service; then
        log "restarting burrow for the new group to take effect"
        systemctl restart burrow.service
    fi
}

# burrow_note_installed NAME: tell the updater that NAME (burrow or a
# registered app) was just installed from its checkout, so that the portal's
# Updates page does not go on showing what was true before: it asks the way
# the portal asks, by leaving the empty file requests/installed-NAME, which
# burrow-update.path sees (deploy/update.sh records the release tag the
# checkout is at, then checks for a newer one). Made as the portal's user,
# whose directory that is. Nothing when the updater is what runs this
# installer (it writes the status itself, and holds the lock a run started
# now would wait for), when NAME is not registered, or when the portal's
# update directory is not there. Never fails: an install is not undone for it.
burrow_note_installed() {
    local name=$1 conf requests=$BURROW_UPDATE_DIR/requests
    [[ -z "${BURROW_UPDATER:-}" ]] || return 0
    if [[ "$name" == burrow ]]; then conf=$BURROW_ETC/burrow.conf; else conf=$BURROW_APPS_DIR/$name.conf; fi
    [[ "$name" =~ $BURROW_NAME_RE && -f "$conf" && -d "$requests" && ! -L "$requests" ]] || return 0
    getent passwd "$BURROW_USER" >/dev/null || return 0
    if runuser -u "$BURROW_USER" -- touch "$requests/installed-$name" 2>/dev/null; then
        log "asked the updater to look at $name again (what is installed, and the latest release)"
    else
        warn "could not leave the updater a request ($requests/installed-$name); the Updates page shows what it knew before until \"Check now\""
    fi
    return 0
}

# _burrow_component_of UNIT: the name of the component (burrow, or an app)
# whose registry entry has UNIT=UNIT; nothing when there is none.
_burrow_component_of() {
    local unit=$1 conf
    for conf in "$BURROW_ETC/burrow.conf" "$BURROW_APPS_DIR"/*.conf; do
        [[ -f "$conf" && "$(burrow_conf_get "$conf" UNIT)" == "$unit" ]] || continue
        if [[ "$conf" == "$BURROW_ETC/burrow.conf" ]]; then echo burrow; else basename "$conf" .conf; fi
        return 0
    done
    return 0
}

# burrow_restart UNIT BINARY: enable and (re)start the service, give it a
# moment to fail if it is going to, and if it did: show its log, put
# BINARY.prev (the binary from before this install) back, start that, and
# stop the installer with status 1. When it runs, the updater is asked to
# look again at the component whose registry entry names UNIT
# (burrow_note_installed).
burrow_restart() {
    local unit=$1 binary=$2 name
    log "reloading systemd and (re)starting ${unit%.service}"
    systemctl daemon-reload
    systemctl enable "$unit" >/dev/null
    # restart also starts a stopped service, and picks up a replaced binary.
    systemctl restart "$unit" || true
    sleep 2
    if systemctl is-active --quiet "$unit"; then
        name=$(_burrow_component_of "$unit" 2>/dev/null) || name=""
        [[ -z "$name" ]] || burrow_note_installed "$name" || true
        return 0
    fi
    echo "$(_burrow_script): $unit is not running; recent log:" >&2
    journalctl -u "$unit" -n 30 --no-pager >&2 || true
    if [[ -f "$binary.prev" ]]; then
        echo "$(_burrow_script): putting the previous binary back ($("$binary.prev" -version 2>/dev/null || echo "$binary.prev"))" >&2
        cp -pf "$binary.prev" "$binary.tmp" && mv -f "$binary.tmp" "$binary"
        systemctl restart "$unit" || true
        sleep 2
        if systemctl is-active --quiet "$unit"; then
            echo "$(_burrow_script): the previous version is running again. If the log above shows the new one" >&2
            echo "    migrated the database before it stopped, the previous version will refuse that schema:" >&2
            echo "    the dump taken before the migration is in the service's backup directory." >&2
        else
            echo "$(_burrow_script): the previous version does not start either:" >&2
            journalctl -u "$unit" -n 15 --no-pager >&2 || true
        fi
    fi
    exit 1
}
