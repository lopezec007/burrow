#!/usr/bin/env bash
# Do the update work the portal asked for: check which version of Burrow or
# of an app is the latest, or install it.
#
# Run as root by burrow-update.service, which burrow-update.path starts when
# /var/lib/burrow/update/requests is not empty. Installed by deploy/install.sh
# as /usr/local/lib/burrow/update.sh (beside install-lib.sh, which it uses).
#
# The portal runs nothing privileged. To ask, it creates an empty file
#
#   /var/lib/burrow/update/requests/<action>-<name>
#
# <action> being "check" or "install" and <name> "burrow" or a registered
# app's name; a third action, "installed", is left by the installers
# themselves (install-lib.sh, burrow_restart) when they are run by hand.
# That directory is the portal's, so everything in it is treated
# as hostile: only the entries' NAMES are read, each is removed without being
# opened or followed, and a name that is not exactly of that form, or does
# not name the portal or an app with an /etc/burrow/apps.d/<name>.conf, is
# dropped. What is then done is fixed, and depends only on the registry file
# (root's), which is parsed, never executed:
#
#   check     as the owner of the checkout the registry names (REPO):
#             git fetch --tags; the latest version is the highest tag of the
#             form v1.2.3, by version order.
#   install   the same; then refuse a checkout with local changes, check the
#             latest tag out (detached), build dist/<name> as the checkout's
#             owner, and run the checkout's deploy/install.sh dist/<name> as
#             root: the same installer as by hand, which keeps the previous
#             binary and puts it back if the new one does not start.
#   installed the installer was run from the checkout (by hand: `git pull &&
#             sudo deploy/install.sh`): what is installed is now the release
#             tag the checkout is at ("" when it is between releases); then
#             a check, so that what the portal shows is not what was true
#             before.
#
# git and the compiler never run as root; the installer does, as it always
# has. So whoever can push a tag to the repository can run code as root here,
# exactly as with `git pull && sudo deploy/install.sh` by hand.
#
# Results, for the portal to show:
#
#   /var/lib/burrow/update/status/<name>.json   {"name", "state": idle|checking|installing|failed,
#                                                "installed", "latest", "checked_utc", "updated_utc", "message"}
#                                               ("" where not known; written beside and renamed into place)
#   /var/lib/burrow/update/log/<name>.log       everything the last run printed
#   /var/lib/burrow/update/notes/<name>.txt     release notes up to the latest release, after each fetch
#   /var/lib/burrow/update/notes/<name>.last.txt  the same for what the last install brought
#
# The release notes are read from git objects only (the latest tag's
# CHANGELOG.md, when it is a plain file, and the release tags' commit
# subjects), as the checkout's owner, never from the working tree. They are
# cut short and stripped of control characters here, and parsed by the portal
# (internal/portal/updates/notes.go has the format); one that cannot be read
# is skipped and fails nothing.
#
# "installed" is the tag the checkout was at after the last install, done here
# or by hand (or, before any, the tag it is exactly at); a check keeps it. One
# run at a time (flock). An installer run from here is told so (BURROW_UPDATER
# in its environment) and leaves no "installed" request: this script writes
# the status itself. An install of Burrow itself restarts the portal; this
# script is its own service, so it finishes and writes its status regardless.
#
# The portal goes first, and a run installs one component at most: what comes
# after the install (the portal's "Update all" asks for several) is put back
# as requests, as the portal's user, before the install starts, so that the
# portal shows them waiting and they outlive this run if it is stopped; and
# burrow-update.path starts the updater again when this run has ended. So
# each install has the unit's time limit to itself, and the apps' installs
# run the update.sh (and install-lib.sh) the portal's install left. One that
# fails says so in its own status and does not stop the others. A component
# left "checking" or "installing" by a run that was stopped part-way is
# marked failed by the next run, which is the only one running.
#
# Testing without root: BURROW_UPDATE_TEST_ROOT=/some/dir makes every path
# above relative to that directory and runs everything as the current user.
# It is ignored when running as root.
set -euo pipefail
umask 027

LIB_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=deploy/install-lib.sh
. "$LIB_DIR/install-lib.sh"

ROOT=""
if [[ $EUID -ne 0 ]]; then
    [[ -n "${BURROW_UPDATE_TEST_ROOT:-}" ]] || die "must be run as root (it is started by burrow-update.service)"
    ROOT=$BURROW_UPDATE_TEST_ROOT
fi
UPDATE_DIR=$ROOT/var/lib/burrow/update
REQ_DIR=$UPDATE_DIR/requests
STATUS_DIR=$UPDATE_DIR/status
LOG_DIR=$UPDATE_DIR/log
NOTES_DIR=$UPDATE_DIR/notes
APPS_DIR=$ROOT/etc/burrow/apps.d
PORTAL_CONF=$ROOT/etc/burrow/burrow.conf
LOCK=${ROOT:-/run}/burrow-update.lock

REQUEST_RE='^(check|install|installed)-([a-z][a-z0-9-]{0,30})$'
# Release tags: v1, v1.2, v1.2.3 (no pre-release suffixes).
TAG_RE='^v[0-9]+(\.[0-9]+){0,3}$'
TIME_RE='^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$'
# A fetch that hangs (a remote that never answers) must not hold the lock for ever.
GIT_TIMEOUT=300
# Of a CHANGELOG.md, its first NOTES_MAX bytes are read (the newest releases
# come first) and of each line its first 1000; of the release tags up to the
# latest, the newest 200, each commit subject cut to 300.
NOTES_MAX=262144

now_utc() { date -u +%Y-%m-%dT%H:%M:%SZ; }

# json_str TEXT: TEXT as the inside of a JSON string, on one line.
json_str() {
    local s=$1
    s=${s//$'\n'/ }
    s=${s//$'\r'/ }
    s=${s//$'\t'/ }
    s=$(printf '%s' "$s" | tr -d '\000-\037' | cut -c1-400)
    s=${s//\\/\\\\}
    s=${s//\"/\\\"}
    printf '%s' "$s"
}

# write_status NAME STATE INSTALLED LATEST CHECKED UPDATED MESSAGE
write_status() {
    local name=$1 tmp=$STATUS_DIR/.$1.json.tmp
    {
        printf '{\n'
        printf '  "name": "%s",\n' "$(json_str "$name")"
        printf '  "state": "%s",\n' "$(json_str "$2")"
        printf '  "installed": "%s",\n' "$(json_str "$3")"
        printf '  "latest": "%s",\n' "$(json_str "$4")"
        printf '  "checked_utc": "%s",\n' "$(json_str "$5")"
        printf '  "updated_utc": "%s",\n' "$(json_str "$6")"
        printf '  "message": "%s"\n' "$(json_str "$7")"
        printf '}\n'
    } >"$tmp"
    chmod 0640 "$tmp"
    [[ $EUID -ne 0 ]] || chgrp "$BURROW_USER" "$tmp"
    mv -f "$tmp" "$STATUS_DIR/$name.json"
}

# prev_field FILE KEY PATTERN: KEY's value in a status file this script wrote
# (one "key": "value" per line), if it matches PATTERN; else nothing.
prev_field() {
    local file=$1 key=$2 re=$3 v=""
    [[ -f "$file" ]] || return 0
    v=$(sed -n 's/^[[:space:]]*"'"$key"'":[[:space:]]*"\(.*\)",\{0,1\}[[:space:]]*$/\1/p' "$file" | head -n1)
    [[ "$v" =~ $re ]] || return 0
    printf '%s' "$v"
}

# fail MSG: inside do_request, stop the request; MSG becomes the status message.
fail() {
    echo "FAILED: $*"
    printf '%s' "$*" >"$WORK/message"
    exit 1
}

# g ARGS...: git in the checkout, as its owner, never prompting.
g() {
    burrow_as_owner "$REPO" env GIT_TERMINAL_PROMPT=0 GIT_SSH_COMMAND='ssh -oBatchMode=yes' \
        timeout "$GIT_TIMEOUT" git -C "$REPO" "$@"
}

# notes_lines TO: the records of a notes file for the releases up to tag TO
# (internal/portal/updates/notes.go): "r TAG SUBJECT" per release tag, then
# "c LINE" per line of TO's CHANGELOG.md. Only git objects are read.
notes_lines() {
    local to=$1 tag subject n=0 started="" mode size
    while read -r tag subject; do
        [[ "$tag" =~ $TAG_RE ]] || continue
        [[ -n "$started" || "$tag" == "$to" ]] || continue
        started=1
        printf 'r %s %s\n' "$tag" "$(printf '%s' "$subject" | tr -d '\000-\037\177' | cut -c1-300)"
        (( ++n < 200 )) || break
    done < <(g for-each-ref --sort=-v:refname \
        --format='%(refname:lstrip=2) %(if)%(*subject)%(then)%(*subject)%(else)%(subject)%(end)' 'refs/tags/v*')
    # A link, a directory or a submodule there is not a changelog.
    mode=$(g ls-tree "$to" -- CHANGELOG.md | cut -d' ' -f1-2)
    if [[ "$mode" != "100644 blob" && "$mode" != "100755 blob" ]]; then
        echo "release notes: $to has no CHANGELOG.md; the release commits' subjects tell what changed" >&2
        return 0
    fi
    size=$(g cat-file -s "$to:CHANGELOG.md")
    (( size <= NOTES_MAX )) || echo "release notes: $to's CHANGELOG.md is $size bytes; only its first $NOTES_MAX are read" >&2
    # Cut short by head (git then dies of SIGPIPE): what was read is all that is wanted.
    g cat-file blob "$to:CHANGELOG.md" | head -c "$NOTES_MAX" | tr -d '\000-\010\013-\037\177' | cut -c1-1000 | sed 's/^/c /' || true
}

# write_notes NAME FROM TO [.last]: notes/NAME.txt (NAME.last.txt), the
# release notes for the update from tag FROM to tag TO. Never fails: notes
# that cannot be read are not worth a failed check or install.
write_notes() {
    local name=$1 from=$2 to=$3 file=$NOTES_DIR/$1${4:-}.txt tmp
    [[ "$to" =~ $TAG_RE ]] || return 0
    [[ "$from" =~ $TAG_RE ]] || from=""
    tmp=$NOTES_DIR/.$name${4:-}.txt.tmp
    if {
        printf 'to %s\nfrom %s\n' "$to" "$from"
        notes_lines "$to"
    } >"$tmp" 2>>"$WORK/notes-errors" && chmod 0640 "$tmp" \
        && { [[ $EUID -ne 0 ]] || chgrp "$BURROW_USER" "$tmp"; } && mv -f "$tmp" "$file"; then
        echo "release notes for ${from:-?} -> $to: $(grep -c '^c ' "$file" || true) changelog lines, $(grep -c '^r ' "$file" || true) release tags"
    else
        rm -f "$tmp"
        echo "release notes for $to could not be written; carrying on"
    fi
    cat "$WORK/notes-errors" 2>/dev/null || true
    rm -f "$WORK/notes-errors"
    return 0
}

# put_back ACTION NAME: leave a request for the next run. As the portal's
# user: requests/ is the portal's, and anything it put there is followed with
# its rights only.
put_back() {
    local f=$REQ_DIR/$1-$2
    if [[ $EUID -eq 0 ]]; then runuser -u "$BURROW_USER" -- touch "$f"; else touch "$f"; fi \
        || { echo "could not leave $1-$2 for the next run" >&2; return 0; }
    echo "$1 $2: waits for the next run"
}

# do_request ACTION NAME CONF: the work, in a subshell whose output is the
# log. Leaves what it found in $WORK/{latest,installed,updated,message}
# (installed: when the file exists, even empty).
do_request() {
    local action=$1 name=$2 conf=$3 latest head_tag prev_installed=$4 before=$4
    echo "=== $(now_utc) $action $name"
    REPO=$(burrow_conf_get "$conf" REPO)
    [[ -n "$REPO" ]] || fail "$conf does not name a REPO (the checkout to update); re-run the installer from the checkout"
    [[ "$REPO" == /* && -d "$REPO" ]] || fail "the checkout $REPO (REPO in $conf) does not exist; re-run the installer from where the checkout is now"
    echo "checkout: $REPO (owner $(stat -c %U "$REPO"))"
    g rev-parse --git-dir >/dev/null 2>&1 || fail "$REPO is not a git checkout"

    if [[ "$action" == installed ]]; then
        # Recorded before the fetch, which may fail: this much is known here.
        head_tag=$(g describe --tags --exact-match --match 'v*' HEAD 2>/dev/null || true)
        [[ "$head_tag" =~ $TAG_RE ]] || head_tag=""
        prev_installed=$head_tag
        printf '%s' "$head_tag" >"$WORK/installed"
        : >"$WORK/updated"
        printf '%s' "deploy/install.sh installed $(g describe --tags --match 'v*' --always HEAD 2>/dev/null || echo "the checkout")" >"$WORK/message"
        echo "deploy/install.sh was run from the checkout, at ${head_tag:-$(g describe --tags --always 2>/dev/null || echo "?") (not a release tag)}"
        # What that install brought: from the tag recorded before it.
        if [[ -n "$head_tag" && "$head_tag" != "$before" ]]; then write_notes "$name" "$before" "$head_tag" .last; fi
    fi

    echo "--- git fetch --tags"
    g fetch --tags --quiet origin || fail "git fetch failed in $REPO: can its owner ($(stat -c %U "$REPO")) reach the remote without being asked for a password or passphrase?"
    latest=$(g tag -l 'v*' --sort=-v:refname | grep -E "$TAG_RE" | head -n1 || true)
    [[ -n "$latest" ]] || fail "the repository has no release tag (v1.2.3)"
    printf '%s' "$latest" >"$WORK/latest"
    head_tag=$(g describe --tags --exact-match --match 'v*' HEAD 2>/dev/null || true)
    [[ "$head_tag" =~ $TAG_RE ]] || head_tag=""
    echo "latest tag: $latest; the checkout is at ${head_tag:-$(g describe --tags --always 2>/dev/null || echo "?")}"
    # Nothing was installed from here yet: the tag the checkout sits on, if
    # any, is the best account of what is installed.
    if [[ -z "$prev_installed" && -n "$head_tag" ]]; then
        prev_installed=$head_tag
        printf '%s' "$head_tag" >"$WORK/installed"
    fi
    write_notes "$name" "$prev_installed" "$latest"
    [[ "$action" == install ]] || return 0

    if [[ "$prev_installed" == "$latest" && "$head_tag" == "$latest" ]]; then
        echo "already at $latest: nothing to install"
        printf '%s' "already at $latest" >"$WORK/message"
        return 0
    fi
    [[ -z "$(g status --porcelain --untracked-files=no)" ]] \
        || fail "the checkout $REPO has local changes; commit, stash or discard them, then try again"
    echo "--- git checkout $latest"
    g checkout --quiet --detach "$latest" || fail "git checkout $latest failed in $REPO"

    echo "--- build"
    ( burrow_build "$REPO" "$name" "$REPO/dist/$name" ) || fail "building $name $latest failed (the log has the compiler's output)"

    [[ -f "$REPO/deploy/install.sh" ]] || fail "$REPO has no deploy/install.sh"
    echo "--- deploy/install.sh dist/$name"
    ( cd "$REPO" && BURROW_UPDATER=1 bash "$REPO/deploy/install.sh" "$REPO/dist/$name" ) \
        || fail "deploy/install.sh of $name $latest failed (the log has its output); what was running before is still installed, or was put back"
    printf '%s' "$latest" >"$WORK/installed"
    : >"$WORK/updated"
    printf '%s' "installed $latest" >"$WORK/message"
    write_notes "$name" "$prev_installed" "$latest" .last
    echo "=== $(now_utc) $name is at $latest"
}

# run_request ACTION NAME CONF: do one request and report it.
run_request() {
    local action=$1 name=$2 conf=$3
    local status=$STATUS_DIR/$name.json logf=$LOG_DIR/$name.log
    local installed latest checked updated message state rc

    installed=$(prev_field "$status" installed "$TAG_RE")
    latest=$(prev_field "$status" latest "$TAG_RE")
    checked=$(prev_field "$status" checked_utc "$TIME_RE")
    updated=$(prev_field "$status" updated_utc "$TIME_RE")
    state=checking; [[ "$action" == install ]] && state=installing
    write_status "$name" "$state" "$installed" "$latest" "$checked" "$updated" ""

    rm -f "$WORK"/latest "$WORK"/installed "$WORK"/updated "$WORK"/message
    : >"$logf"
    chmod 0640 "$logf"
    [[ $EUID -ne 0 ]] || chgrp "$BURROW_USER" "$logf"
    # The request stops at its first error (set -e in the subshell), which
    # only works where errexit is not being ignored: so not as
    # `( ... ) || rc=$?`, and main calls this function plainly, with errexit off.
    ( set -e; do_request "$action" "$name" "$conf" "$installed" ) >>"$logf" 2>&1 </dev/null
    rc=$?

    # The fetch succeeded when it got as far as naming the latest tag.
    if [[ -s "$WORK/latest" ]]; then latest=$(<"$WORK/latest"); checked=$(now_utc); fi
    [[ ! -e "$WORK/installed" ]] || installed=$(<"$WORK/installed")
    [[ ! -e "$WORK/updated" ]] || updated=$(now_utc)
    message=""
    [[ ! -s "$WORK/message" ]] || message=$(<"$WORK/message")
    if [[ $rc -eq 0 ]]; then
        state=idle
        echo "$action $name: ${message:-latest $latest, installed ${installed:-unknown}}"
    else
        state=failed
        # Stopped by something other than fail(): the log's last line says what.
        [[ -n "$message" ]] || message=$(grep -v '^[[:space:]]*$' "$logf" | tail -n1 || true)
        [[ -n "$message" ]] || message="$action failed (status $rc)"
        echo "$action $name FAILED: $message" >&2
    fi
    write_status "$name" "$state" "$installed" "$latest" "$checked" "$updated" "$message"
}

main() {
    local name action comp conf entries=() comps=() order=() c i f st
    local -A want=()

    [[ -d "$REQ_DIR" && ! -L "$REQ_DIR" ]] || die "$REQ_DIR is not a directory: run Burrow's deploy/install.sh"
    install -d -m 0750 "$STATUS_DIR" "$LOG_DIR" "$NOTES_DIR"
    if [[ $EUID -eq 0 ]]; then chgrp "$BURROW_USER" "$STATUS_DIR" "$LOG_DIR" "$NOTES_DIR"; fi

    exec 9>"$LOCK"
    flock 9

    WORK=$(mktemp -d)
    trap 'rm -rf "$WORK"' EXIT

    # Nothing else runs while this holds the lock: a component still said to
    # be checking or installing was left so by a run that was stopped.
    for f in "$STATUS_DIR"/*.json; do
        [[ -f "$f" ]] || continue
        st=$(prev_field "$f" state '^(checking|installing)$')
        name=$(basename "$f" .json)
        [[ -n "$st" && "$name" =~ ^[a-z][a-z0-9-]{0,30}$ ]] || continue
        write_status "$name" failed "$(prev_field "$f" installed "$TAG_RE")" "$(prev_field "$f" latest "$TAG_RE")" \
            "$(prev_field "$f" checked_utc "$TIME_RE")" "$(prev_field "$f" updated_utc "$TIME_RE")" \
            "the updater was stopped before this ${st%ing} finished (the log shows how far it got)"
    done

    # The requests: names only. Each entry is removed, whatever it is, before
    # anything is done about it, so a request is never run twice and a strange
    # entry cannot keep the watcher firing.
    mapfile -d '' entries < <(find "$REQ_DIR" -mindepth 1 -maxdepth 1 -printf '%f\0')
    for name in "${entries[@]}"; do
        rm -rf --one-file-system -- "$REQ_DIR/$name" || true
        if [[ ! "$name" =~ $REQUEST_RE ]]; then
            echo "ignoring a request with an unexpected name" >&2
            continue
        fi
        action=${BASH_REMATCH[1]}
        comp=${BASH_REMATCH[2]}
        if [[ "$comp" == burrow ]]; then conf=$PORTAL_CONF; else conf=$APPS_DIR/$comp.conf; fi
        if [[ ! -f "$conf" ]]; then
            echo "ignoring $action for '$comp': not a registered component" >&2
            continue
        fi
        # An install includes the check, and so does "installed".
        if [[ -z "${want[$comp]:-}" ]]; then comps+=("$comp"); fi
        case "${want[$comp]:-}:$action" in
            install:*|installed:check) ;;
            *) want[$comp]=$action ;;
        esac
    done

    # The portal first: an app's new installer may need the new install-lib.sh.
    for c in burrow "${comps[@]}"; do
        if [[ -n "${want[$c]:-}" && " ${order[*]} " != *" $c "* ]]; then order+=("$c"); fi
    done
    # From here on a failure is one request's, reported in its status; it
    # does not stop the others. An install is this run's last: what follows
    # it is put back first (see the top of this file).
    set +e
    for i in "${!order[@]}"; do
        c=${order[$i]}
        action=${want[$c]}
        if [[ "$c" == burrow ]]; then conf=$PORTAL_CONF; else conf=$APPS_DIR/$c.conf; fi
        if [[ "$action" == install ]]; then
            for name in "${order[@]:i+1}"; do put_back "${want[$name]}" "$name"; done
            run_request "$action" "$c" "$conf"
            break
        fi
        run_request "$action" "$c" "$conf"
    done
}

# Everything above is read before any of it runs: an install of Burrow
# replaces this file while it is running.
main "$@"; exit 0
