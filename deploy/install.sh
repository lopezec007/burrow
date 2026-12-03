#!/usr/bin/env bash
# Install or upgrade Burrow, the portal, as a systemd service on Debian 13.
#
# Usage (as root):
#   deploy/install.sh                # build with the local Go toolchain
#   deploy/install.sh dist/burrow    # install a prebuilt binary (e.g. from `make dist`)
#
# Environment:
#   BURROW_SKIP_PACKAGES=1   do not apt-get install anything (PostgreSQL and
#                            git are then your business)
#
# What it does:
#   1. installs PostgreSQL, git and ca-certificates from Debian's
#      repositories, unless already present;
#   2. creates the system user "burrow"; the PostgreSQL database "burrow" with
#      the role "burrow" (the portal logs in over the local socket by peer
#      authentication, so there is no database password), its schema Core,
#      and the role "burrow_apps" every app's role is made a member of;
#   3. installs the binary, the scripts the app installers and the updater
#      share (/usr/local/lib/burrow), the systemd units, /etc/burrow/burrow.env,
#      the app registry /etc/burrow/apps.d and the portal's own entry
#      /etc/burrow/burrow.conf (which names this checkout as what the
#      Updates page updates);
#   4. starts the portal on ports 443 and 80, which creates or upgrades the
#      Core schema itself (an existing one is first dumped to
#      /var/lib/burrow/backups), and the watcher that runs the updates the
#      portal asks for.
#
# Idempotent: re-running upgrades the binary, scripts and units and restarts
# the portal; /etc/burrow/burrow.env, the registry and the database are left
# as they are. If the new binary does not start, the previous one is put
# back.
#
# The apps are installed afterwards, each from its own checkout
# (sudo deploy/install.sh there): they register themselves with the portal.
set -euo pipefail

REPO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DEPLOY_DIR="$REPO_DIR/deploy"
# shellcheck source=deploy/install-lib.sh
. "$DEPLOY_DIR/install-lib.sh"

SVC_USER=$BURROW_USER
DB_NAME=$BURROW_DB
BIN_DST=$BURROW_BIN
ENV_DST=$BURROW_ETC/burrow.env
CONF_DST=$BURROW_ETC/burrow.conf
STATE_DIR=/var/lib/burrow
UPDATE_DIR=$STATE_DIR/update
# git: the updater fetches tags with it. ca-certificates: git over HTTPS.
PACKAGES=(postgresql git ca-certificates)
UNITS=(burrow.service burrow-update.service burrow-update.path)

burrow_require_root "$@"
for f in "${UNITS[@]}" burrow.env.example update.sh install-lib.sh; do
    [[ -f "$DEPLOY_DIR/$f" ]] || die "deploy files not found in $DEPLOY_DIR (missing $f)"
done
case "$REPO_DIR" in
    *\"*|*$'\n'*) die "this checkout's path ($REPO_DIR) contains a quote or a newline; move it" ;;
esac

# --- 1. Obtain the binary ---------------------------------------------------
# First, so a build failure leaves the machine untouched.
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

if [[ $# -ge 1 ]]; then
    BIN_SRC=$1
    [[ -f "$BIN_SRC" ]] || die "prebuilt binary not found: $BIN_SRC"
    [[ -x "$BIN_SRC" ]] || die "prebuilt binary is not executable: $BIN_SRC"
    log "using prebuilt binary $BIN_SRC"
else
    BIN_SRC="$TMP/burrow"
    burrow_build "$REPO_DIR" burrow "$BIN_SRC"
fi
"$BIN_SRC" -version >/dev/null || die "$BIN_SRC does not run on this machine"

# --- 2. Packages -------------------------------------------------------------
burrow_packages "${PACKAGES[@]}"

# --- 3. System user ----------------------------------------------------------
burrow_system_user "$SVC_USER" "burrow portal"

# --- 4. Database -------------------------------------------------------------
# One database for the portal and every app: the role burrow owns it and its
# schema Core; burrow_apps is the group role through which the apps' roles
# may read Core.Users (the grants on the table itself are made by the Core
# migration, when the portal starts). Only for the local socket (the
# default): a database on another host is prepared there.
db_url=$(burrow_env_get "$ENV_DST" BURROW_DATABASE_URL)
if [[ -n "$db_url" && "$db_url" != *"host=/var/run/postgresql"* ]]; then
    log "BURROW_DATABASE_URL in $ENV_DST points elsewhere: not creating a local database"
    warn "the app installers expect database $DB_NAME on this machine's PostgreSQL; on another host the roles and schemas are yours to make"
else
    burrow_pg_ready
    for role in "$SVC_USER:LOGIN" "$BURROW_APPS_ROLE:NOLOGIN"; do
        if [[ $(burrow_pg -c "SELECT 1 FROM pg_roles WHERE rolname = '${role%%:*}'") == 1 ]]; then
            log "database role ${role%%:*} already exists"
        else
            log "creating database role ${role%%:*}"
            burrow_pg -c "CREATE ROLE ${role%%:*} ${role##*:}"
        fi
    done
    if [[ $(burrow_pg -c "SELECT 1 FROM pg_database WHERE datname = '$DB_NAME'") == 1 ]]; then
        log "database $DB_NAME already exists"
    else
        log "creating database $DB_NAME (owner $SVC_USER)"
        burrow_pg -c "CREATE DATABASE $DB_NAME OWNER $SVC_USER ENCODING 'UTF8' TEMPLATE template0"
    fi
    if [[ $(burrow_pg -d "$DB_NAME" -c "SELECT 1 FROM pg_namespace WHERE nspname = 'core'") == 1 ]]; then
        log "schema Core already exists"
    else
        log "creating schema Core (owner $SVC_USER)"
        burrow_pg -d "$DB_NAME" -c "CREATE SCHEMA Core AUTHORIZATION $SVC_USER"
    fi
    # The portal's own sessions work in Core; the apps may look into it (what
    # they may read there is granted table by table, by the Core migration).
    burrow_pg -c "ALTER ROLE $SVC_USER IN DATABASE $DB_NAME SET search_path = core" >/dev/null
    burrow_pg -d "$DB_NAME" -c "GRANT USAGE ON SCHEMA Core TO $BURROW_APPS_ROLE" >/dev/null
fi

# --- 5. Binary ---------------------------------------------------------------
burrow_install_binary "$BIN_SRC" "$BIN_DST"

# --- 6. Shared scripts -------------------------------------------------------
# Renamed into place: the updater may be the one running this installer, and
# a shell reads its script as it goes.
log "installing $BURROW_LIB_DIR/{install-lib.sh,update.sh}"
install -d -m 0755 "$BURROW_LIB_DIR"
for f in install-lib.sh update.sh; do
    mode=0644; [[ $f == update.sh ]] && mode=0755
    install -m "$mode" "$DEPLOY_DIR/$f" "$BURROW_LIB_DIR/.$f.tmp"
    mv -f "$BURROW_LIB_DIR/.$f.tmp" "$BURROW_LIB_DIR/$f"
done
# A Let's Encrypt certificate set up by deploy/setup-cert.sh: keep its renewal
# script and units in step with this version.
if [[ -f "$BURROW_ETC/cert.env" ]]; then
    log "updating the certificate renewal (burrow-cert) script and units"
    install -m 0755 "$DEPLOY_DIR/burrow-cert.sh" "$BURROW_LIB_DIR/burrow-cert.sh"
    install -m 0644 "$DEPLOY_DIR/burrow-cert.service" "$BURROW_UNIT_DIR/burrow-cert.service"
    install -m 0644 "$DEPLOY_DIR/burrow-cert.timer" "$BURROW_UNIT_DIR/burrow-cert.timer"
fi

# --- 7. Configuration and the registry ---------------------------------------
burrow_install_env "$DEPLOY_DIR/burrow.env.example" "$ENV_DST" "$SVC_USER"
install -d -m 0755 "$BURROW_APPS_DIR"
# The portal's own entry: what the Updates page calls "burrow" and where the
# updater finds its checkout. Rewritten every time, so it follows a checkout
# that moved.
log "writing $CONF_DST (REPO=$REPO_DIR)"
cat >"$BURROW_ETC/.burrow.conf.tmp" <<EOF
# The portal's own entry in the registry, written by deploy/install.sh
# (the apps' entries are in apps.d/). REPO is the checkout the Updates page
# updates: the one deploy/install.sh was last run from.
NAME=burrow
TITLE=Burrow
DESCRIPTION="The portal"
UNIT=burrow.service
BINARY=$BIN_DST
REPO="$REPO_DIR"
EOF
chmod 0644 "$BURROW_ETC/.burrow.conf.tmp"
mv -f "$BURROW_ETC/.burrow.conf.tmp" "$CONF_DST"

# --- 8. State ----------------------------------------------------------------
# /var/lib/burrow and update/ are root's, so the portal cannot swap the
# directories the updater (root) writes its results into; the portal owns
# only what it writes itself: tls/, backups/ and update/requests/ (which the
# unit also declares as its state directories).
install -d -m 0750 -o root -g "$SVC_USER" "$STATE_DIR" "$UPDATE_DIR"
install -d -m 0700 -o "$SVC_USER" -g "$SVC_USER" "$STATE_DIR/tls" "$STATE_DIR/backups" "$UPDATE_DIR/requests"
install -d -m 0750 -o root -g "$SVC_USER" "$UPDATE_DIR/status" "$UPDATE_DIR/log" "$UPDATE_DIR/notes"

# --- 9. Units and service ----------------------------------------------------
units=()
for u in "${UNITS[@]}"; do units+=("$DEPLOY_DIR/$u"); done
burrow_install_unit "${units[@]}"
burrow_restart burrow.service "$BIN_DST"
# The watcher for update requests. Left alone when it is already running: the
# updater itself may be what is running this installer.
systemctl enable burrow-update.path >/dev/null
systemctl is-active --quiet burrow-update.path || systemctl start burrow-update.path

# --- 10. Report --------------------------------------------------------------
addr=$(burrow_env_get "$ENV_DST" BURROW_ADDR)
addr=${addr:-0.0.0.0:443}
host=${addr%:*}
port=${addr##*:}
if [[ -z "$host" || "$host" == "0.0.0.0" || "$host" == "[::]" || "$host" == "::" ]]; then
    host=$(hostname -I 2>/dev/null | awk '{print $1}')
    host=${host:-$(hostname)}
fi
tls=$(burrow_env_get "$ENV_DST" BURROW_TLS)
scheme=https; default_port=443
[[ "$tls" == "off" ]] && { scheme=http; default_port=80; }
url="$scheme://$host"
[[ "$port" == "$default_port" ]] || url="$url:$port"
own_cert=$(burrow_env_get "$ENV_DST" BURROW_TLS_CERT)
tls_dir=$(burrow_env_get "$ENV_DST" BURROW_TLS_DIR)
tls_dir=${tls_dir:-$STATE_DIR/tls}

echo
echo "$("$BIN_DST" -version) is running."
echo "  URL:       $url/"
if [[ $scheme == https && -z "$own_cert" ]]; then
    fp=""
    if command -v openssl >/dev/null && [[ -f "$tls_dir/cert.pem" ]]; then
        fp=$(openssl x509 -noout -fingerprint -sha256 -in "$tls_dir/cert.pem" | cut -d= -f2)
    fi
    echo "  HTTPS:     self-signed certificate in $tls_dir; the browser will warn about it once."
    echo "             Accept it after checking its SHA-256 fingerprint is ${fp:-the one in: journalctl -u burrow | grep fingerprint}"
    echo "             For a trusted one (Let's Encrypt through Cloudflare DNS): sudo deploy/setup-cert.sh"
fi
echo "  Login:     on a new installation the login page asks for your name and a password and makes"
echo "             you the first user, an admin. Add the others under Users."
echo "  Apps:      none yet? Install each from its own checkout (sudo deploy/install.sh there);"
registered=$(find "$BURROW_APPS_DIR" -maxdepth 1 -name '*.conf' -printf '%f\n' 2>/dev/null | sed 's/\.conf$//' | sort | tr '\n' ' ')
echo "             registered now: ${registered:-none}"
echo "  Updates:   the Updates page installs the latest v* tag of this checkout ($REPO_DIR)"
echo "             and of each app's; by hand: git pull && sudo deploy/install.sh"
echo "  Config:    $ENV_DST   (edit, then: systemctl restart burrow)"
echo "  Database:  PostgreSQL database \"$DB_NAME\", schema Core   (sudo -u postgres psql $DB_NAME)"
echo "  Backup:    sudo -u postgres pg_dump -Fc $DB_NAME > burrow-\$(date +%F).dump   (the portal and every app)"
echo "  Logs:      journalctl -u burrow -f      updates: journalctl -u burrow-update"
