#!/usr/bin/env bash
# The inside of rehearse.sh: sets the namespace up, runs the scenario, tears down.
set -euo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
[[ $(id -u) == 0 && -e /proc/self/uid_map ]] && ! grep -q '^ *0 *0 ' /proc/self/uid_map \
    || { echo "inside.sh is run by rehearse.sh, in its namespace" >&2; exit 2; }
export PATH=$HERE/stubs:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
# For a scenario that can also be started on its own: it is inside.
export REHEARSAL=1
R=$(mktemp -d "${REHEARSE_TMPDIR:-${TMPDIR:-/tmp}}/rehearse.XXXXXX")
PGB=$(ls -d /usr/lib/postgresql/*/bin 2>/dev/null | sort -V | tail -n1)
[[ -x "$PGB/initdb" ]] || { echo "inside.sh: PostgreSQL's binaries not found under /usr/lib/postgresql" >&2; exit 2; }

teardown() {
    local rc=$?
    set +e
    for f in /run/fake-systemd/pid/*; do [[ -f $f ]] && kill "$(cat "$f")" 2>/dev/null; done
    runuser -u postgres -- "$PGB/pg_ctl" -D /var/lib/postgresql/data -m immediate stop >/dev/null 2>&1
    cd /
    umount -l /var/lib/dpkg /usr/local/go 2>/dev/null
    umount -l /run /var/lib /usr/local /etc 2>/dev/null
    # The scratch tree is removed from within (its files belong to this
    # namespace's users). Nothing of the machine's is ever mounted inside it
    # (see below), and rm is told to stay on its file system besides.
    if grep -q " $R/" /proc/self/mountinfo; then
        echo "inside.sh: something is mounted inside $R; not removing it" >&2
    else
        rm -rf --one-file-system "$R"
    fi
    exit $rc
}
trap teardown EXIT

mkdir -p "$R"/{etc,usrlocal/{bin,lib,sbin},varlib,run}
cp -a /etc/. "$R/etc/" 2>/dev/null || true
: >"$R/etc/shadow"; : >"$R/etc/gshadow"; chmod 0640 "$R/etc/shadow" "$R/etc/gshadow"
# Nothing of this machine's own installation of what is being rehearsed.
for name in burrow squirrel packrat planner ${REHEARSE_FORGET:-}; do
    rm -rf "$R/etc/$name" "$R"/etc/systemd/system/"$name"*
    sed -i "/^$name:/d" "$R/etc/passwd" "$R/etc/group"
done
# The machine's own directories that are still wanted (the Go toolchain, the
# package database, read only) are held at /mnt while their parent is
# replaced, and then mounted in the new parent: on its path in this
# namespace, never on a path inside $R.
keep() { # keep DIR SCRATCH PARENT: replace PARENT with SCRATCH, DIR (inside PARENT) kept
    local dir=$1 scratch=$2 parent=$3 had=0
    if [[ -d $dir ]]; then mount --bind "$dir" /mnt; had=1; mkdir -p "$scratch/${dir#"$parent"/}"; fi
    mount --bind "$scratch" "$parent"
    if [[ $had == 1 ]]; then mount --bind -o ro /mnt "$dir" 2>/dev/null || mount --bind /mnt "$dir"; umount /mnt; fi
}
mount --bind "$R/etc" /etc
keep /usr/local/go "$R/usrlocal" /usr/local
keep /var/lib/dpkg "$R/varlib" /var/lib
mount --bind "$R/run" /run
chmod 0755 /etc /usr/local /var/lib /run
mkdir -p /run/fake-systemd /etc/systemd/system

install -d -m 0755 -o postgres -g postgres /var/lib/postgresql /run/postgresql
runuser -u postgres -- "$PGB/initdb" -D /var/lib/postgresql/data -E UTF8 --locale=C.UTF-8 \
    --auth-local=peer --auth-host=reject >/dev/null
runuser -u postgres -- "$PGB/pg_ctl" -D /var/lib/postgresql/data -w -l /var/lib/postgresql/log \
    -o "-c listen_addresses='' -c unix_socket_directories=/run/postgresql" start >/dev/null
echo "### rehearsal namespace ready (root here is $(awk '$1==0{print "uid "$2}' /proc/self/uid_map) outside; $(runuser -u postgres -- psql -XtAc 'show server_version' | sed 's/^/PostgreSQL /'))"

bash "$@"
