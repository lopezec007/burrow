#!/usr/bin/env bash
# Rehearse installers as root without being root, and without touching this
# machine: run a scenario script as uid 0 of a private user, mount and pid
# namespace in which /etc, /usr/local, /var/lib and /run are scratch copies,
# PostgreSQL is a throwaway cluster of the namespace's own (peer
# authentication, like Debian's), and systemctl, journalctl and apt-get are
# the stand-ins in stubs/.
#
# Usage:
#   deploy/rehearse/rehearse.sh SCENARIO.sh [ARG...]
#
# The scenario runs as "root" with the stand-ins first on PATH. In it, the
# real installers run unchanged: useradd, runuser, chown, install -o, peer
# authentication as the service's role, the unix sockets and their groups
# all behave as on a server. What is NOT real: systemd (the stand-in starts a
# unit's ExecStart as its User with its Environment, EnvironmentFile,
# RuntimeDirectory and StateDirectory, and nothing else: no sandboxing, no
# path or timer units firing), the packages (apt-get only says what it was
# asked), and the network namespace, which is the host's: pick ports nobody
# else uses, and bind them to 127.0.0.1.
#
# The exit status is the scenario's. Everything is removed afterwards.
#
# Needs: unprivileged user namespaces with a subuid range (/etc/subuid, the
# uidmap package), and PostgreSQL's binaries (/usr/lib/postgresql/*/bin).
# When two rehearsals run at once, give each its own ports; do not let both
# build into the same checkout's dist/ (pass the installers a prebuilt
# binary: deploy/install.sh PATH).
set -euo pipefail
[[ $# -ge 1 ]] || { sed -n '2,/^set -euo/p' "$0" | sed 's/^# \{0,1\}//; /^set -euo/d'; exit 2; }
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
scenario=$(readlink -f "$1"); shift
[[ -f "$scenario" ]] || { echo "rehearse.sh: no such scenario: $scenario" >&2; exit 2; }
exec unshare --map-root-user --map-auto --mount --pid --fork --mount-proc \
    bash "$HERE/inside.sh" "$scenario" "$@"
