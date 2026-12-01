#!/usr/bin/env bash
# Remove the Burrow portal from this machine.
#
# Usage (as root):
#   deploy/uninstall.sh            # stop and remove the portal: its services, units,
#                                  # binary and /usr/local/lib/burrow; KEEP the database,
#                                  # /etc/burrow (configuration and the app registry),
#                                  # /var/lib/burrow and the system user
#   deploy/uninstall.sh --purge    # also DROP the database and its roles, and remove
#                                  # /etc/burrow, /var/lib/burrow and the system user (asks first)
#
# The apps are reachable only through the portal: with it gone they keep
# running but nothing can talk to them, and their installers will not run
# (they use /usr/local/lib/burrow/install-lib.sh). Re-running deploy/install.sh
# puts everything back as it was.
#
# --purge refuses while an app is still registered or still has a schema in
# the database: the database is theirs too. Uninstall each app with its own
# deploy/uninstall.sh --purge first.
#
# PostgreSQL itself is left installed either way.
set -euo pipefail

SVC_USER=burrow
DB_NAME=burrow
APPS_ROLE=burrow_apps
APPS_DIR=/etc/burrow/apps.d
PURGE=0
[[ "${1:-}" == "--purge" ]] && PURGE=1

die() { echo "uninstall.sh: $*" >&2; exit 1; }
log() { echo "==> $*"; }
pg() { runuser -u postgres -- psql -X -v ON_ERROR_STOP=1 -tA "$@"; }

[[ $EUID -eq 0 ]] || die "must be run as root (try: sudo $0 $*)"

registered=$(find "$APPS_DIR" -maxdepth 1 -name '*.conf' -printf '%f\n' 2>/dev/null | sed 's/\.conf$//' | sort | tr '\n' ' ')
pg_up=0
if command -v psql >/dev/null && runuser -u postgres -- psql -X -tAc 'SELECT 1' >/dev/null 2>&1; then pg_up=1; fi

# Decide about --purge before touching anything.
if [[ $PURGE -eq 1 ]]; then
    [[ -z "$registered" ]] || die "--purge refused: these apps are still registered: $registered
Their data is in the same database. Remove each with its own deploy/uninstall.sh --purge first."
    if [[ $pg_up -eq 1 && $(pg -c "SELECT 1 FROM pg_database WHERE datname = '$DB_NAME'") == 1 ]]; then
        schemas=$(pg -d "$DB_NAME" -c "SELECT string_agg(nspname, ' ' ORDER BY nspname) FROM pg_namespace
            WHERE nspname NOT IN ('core', 'public', 'information_schema') AND nspname NOT LIKE 'pg\_%'")
        [[ -z "$schemas" ]] || die "--purge refused: database $DB_NAME still holds the schemas of: $schemas
Remove each app with its own deploy/uninstall.sh --purge first (or drop the schema yourself)."
    fi
fi

for unit in burrow.service burrow-update.path burrow-update.service burrow-cert.timer burrow-cert.service; do
    if systemctl list-unit-files "$unit" >/dev/null 2>&1; then
        log "stopping and disabling $unit"
        systemctl disable --now "$unit" >/dev/null 2>&1 || true
    fi
    rm -f "/etc/systemd/system/$unit"
done
systemctl daemon-reload
log "removing /usr/local/bin/burrow and /usr/local/lib/burrow"
rm -f /usr/local/bin/burrow /usr/local/bin/burrow.prev
rm -rf /usr/local/lib/burrow

if [[ $PURGE -eq 0 ]]; then
    echo
    echo "Portal removed. Kept: the PostgreSQL database \"$DB_NAME\" (the portal's users and every app's data),"
    echo "/etc/burrow, /var/lib/burrow and the system user."
    [[ -z "$registered" ]] || echo "Still registered, and now unreachable until Burrow is installed again: $registered"
    echo "Re-run with --purge to delete those too."
    exit 0
fi

echo
echo "--purge will permanently DELETE the PostgreSQL database \"$DB_NAME\": every"
echo "user, password, session and API token of the portal, and the dumps of it in"
echo "/var/lib/burrow/backups. There is no undo."
read -r -p "Type the database name to confirm: " answer
[[ "$answer" == "$DB_NAME" ]] || die "not confirmed; the database, /etc/burrow and /var/lib/burrow were not deleted"

if [[ $pg_up -eq 1 ]]; then
    log "dropping database $DB_NAME and the roles $SVC_USER and $APPS_ROLE"
    pg -c "DROP DATABASE IF EXISTS $DB_NAME"
    pg -c "DROP ROLE IF EXISTS $SVC_USER"
    pg -c "DROP ROLE IF EXISTS $APPS_ROLE"
else
    echo "uninstall.sh: warning: PostgreSQL is not reachable; database not dropped" >&2
fi
log "removing /etc/burrow, /var/lib/burrow and /var/lib/burrow-cert"
rm -rf /etc/burrow /var/lib/burrow /var/lib/burrow-cert
if getent passwd "$SVC_USER" >/dev/null; then
    log "removing system user $SVC_USER"
    userdel "$SVC_USER" || true
fi
echo "Purged."
