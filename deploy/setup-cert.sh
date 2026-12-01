#!/usr/bin/env bash
# Switch Burrow from its self-signed certificate to a Let's Encrypt one,
# obtained and renewed automatically through Cloudflare DNS (DNS-01: the
# server never needs to be reachable from the internet).
#
# Usage (as root, after deploy/install.sh):
#   deploy/setup-cert.sh        # first run creates /etc/burrow/cert.env: fill it in, run again
#
# What it does:
#   0. on its first run, if Squirrel 0.7 had such a certificate of its own
#      (/etc/squirrel/cert.env), adopts it: the configuration, lego's state
#      (the Let's Encrypt account and the certificate issued to it) and the
#      certificate being served are copied over, so nothing has to be filled
#      in or issued again;
#   1. installs lego (the Let's Encrypt client), the official release pinned
#      to LEGO_VERSION and checked against LEGO_SHA256, as
#      /usr/local/lib/burrow/lego. Debian's lego package is built without
#      most DNS providers, Cloudflare among them;
#   2. installs /usr/local/lib/burrow/burrow-cert.sh and the
#      burrow-cert.service / .timer units;
#   3. gets the certificate now (systemctl start burrow-cert) into
#      /etc/burrow/tls/{cert,key}.pem;
#   4. points the portal at it (BURROW_TLS_CERT / BURROW_TLS_KEY in
#      /etc/burrow/burrow.env) and restarts it once;
#   5. enables the daily renewal timer. Renewed files are picked up by the
#      running portal within a minute, no restart.
#
# Idempotent: run it again after changing cert.env (e.g. leaving staging).
set -euo pipefail

REPO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DEPLOY_DIR="$REPO_DIR/deploy"
ENV_DIR=/etc/burrow
CERT_ENV=$ENV_DIR/cert.env
SVC_ENV=$ENV_DIR/burrow.env
LIB_DIR=/usr/local/lib/burrow
TLS_DIR=$ENV_DIR/tls
STATE_DIR=/var/lib/burrow-cert
LEGO=$LIB_DIR/lego
# The official linux/amd64 release from github.com/go-acme/lego; the hash is
# the one in that release's lego_4.35.2_checksums.txt. To upgrade, change
# both (and check the new release's flags against burrow-cert.sh).
LEGO_VERSION=4.35.2
LEGO_SHA256=ee5be4bf457de8e3efa86a51651c75c87f0ee0e4e9f3ae14f6034d68365770f3

# What Squirrel 0.7 left, when it had a Let's Encrypt certificate of its own.
OLD_ENV=/etc/squirrel/cert.env
OLD_STATE=/var/lib/squirrel-cert
OLD_TLS=/etc/squirrel/tls
OLD_LEGO=/usr/local/lib/squirrel/lego

die() { echo "setup-cert.sh: $*" >&2; exit 1; }
log() { echo "==> $*"; }

[[ $EUID -eq 0 ]] || die "must be run as root (try: sudo $0)"
[[ -f /etc/systemd/system/burrow.service ]] || die "burrow is not installed yet: run deploy/install.sh first"

# --- 0. Adopt Squirrel's -----------------------------------------------------
install -d -m 0755 "$ENV_DIR" "$LIB_DIR"
adopted=0
if [[ ! -f "$CERT_ENV" && -f "$OLD_ENV" ]]; then
    log "adopting Squirrel's Let's Encrypt setup ($OLD_ENV): its configuration, account and certificate"
    install -m 0600 -o root -g root "$OLD_ENV" "$CERT_ENV"
    # lego's state: with it, the certificate is renewed on the same account
    # when due; without it, a new account and a new certificate would be made.
    if [[ -d "$OLD_STATE" && ! -e "$STATE_DIR/accounts" && ! -e "$STATE_DIR/certificates" ]]; then
        install -d -m 0700 -o root -g root "$STATE_DIR"
        cp -a "$OLD_STATE/." "$STATE_DIR/"
        log "copied lego's state from $OLD_STATE to $STATE_DIR"
    fi
    # The certificate itself, so the portal can serve it at once.
    if [[ -f "$OLD_TLS/cert.pem" && -f "$OLD_TLS/key.pem" && ! -f "$TLS_DIR/cert.pem" ]]; then
        install -d -m 0750 -o root -g burrow "$TLS_DIR"
        install -m 0640 -o root -g burrow "$OLD_TLS/key.pem" "$TLS_DIR/key.pem"
        install -m 0640 -o root -g burrow "$OLD_TLS/cert.pem" "$TLS_DIR/cert.pem"
        log "copied the certificate from $OLD_TLS to $TLS_DIR"
    fi
    adopted=1
fi
# The same pinned lego, if Squirrel's setup already downloaded it.
if [[ ! -x "$LEGO" && -x "$OLD_LEGO" ]]; then
    install -m 0755 "$OLD_LEGO" "$LEGO"
fi

# --- 1. lego -----------------------------------------------------------------
dl=$(mktemp -d)
trap 'rm -rf "$dl"' EXIT
# lego creates its data directory (default ./.lego) whenever it starts, even
# for these checks: keep it in the scratch directory.
export LEGO_PATH=$dl/state
if [[ -x "$LEGO" ]] && "$LEGO" --version 2>/dev/null | grep -q "version $LEGO_VERSION " \
   && "$LEGO" dnshelp -c cloudflare >/dev/null 2>&1; then
    log "lego $LEGO_VERSION already in $LEGO"
else
    [[ $(uname -m) == x86_64 ]] || die "the pinned lego release is for x86-64; put a lego $LEGO_VERSION for $(uname -m) at $LEGO yourself"
    command -v curl >/dev/null || { log "installing curl"; apt-get update; DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends curl; }
    url="https://github.com/go-acme/lego/releases/download/v$LEGO_VERSION/lego_v${LEGO_VERSION}_linux_amd64.tar.gz"
    log "downloading lego $LEGO_VERSION ($url)"
    curl -fsSL --proto '=https' -o "$dl/lego.tar.gz" "$url" || die "downloading lego failed"
    echo "$LEGO_SHA256  $dl/lego.tar.gz" | sha256sum -c --quiet - \
        || die "the downloaded lego does not have the expected SHA-256 ($LEGO_SHA256); not installed"
    tar -xzf "$dl/lego.tar.gz" -C "$dl" lego
    install -m 0755 "$dl/lego" "$LEGO"
    out=$("$LEGO" dnshelp -c cloudflare 2>&1) || die "$LEGO cannot do Cloudflare DNS: $out"
    log "installed $("$LEGO" --version)"
fi

# --- 2. Configuration ----------------------------------------------------------
if [[ ! -f "$CERT_ENV" ]]; then
    install -m 0600 -o root -g root "$DEPLOY_DIR/cert.env.example" "$CERT_ENV"
    echo
    echo "Created $CERT_ENV. Fill in CERT_DOMAINS, CERT_EMAIL and CF_DNS_API_TOKEN"
    echo "(sudoedit $CERT_ENV), then run $0 again."
    exit 0
fi
chmod 0600 "$CERT_ENV"
# shellcheck disable=SC1090
( set -a; . "$CERT_ENV"
  [[ -n "${CERT_DOMAINS:-}" && "$CERT_DOMAINS" != *example.com* ]] || die "set CERT_DOMAINS in $CERT_ENV"
  [[ -n "${CERT_EMAIL:-}" && "$CERT_EMAIL" != *example.com* ]] || die "set CERT_EMAIL in $CERT_ENV"
  [[ -n "${CF_DNS_API_TOKEN:-}" ]] || die "set CF_DNS_API_TOKEN in $CERT_ENV" )

# --- 3. Script and units -----------------------------------------------------
log "installing $LIB_DIR/burrow-cert.sh and the burrow-cert units"
install -m 0755 "$DEPLOY_DIR/burrow-cert.sh" "$LIB_DIR/burrow-cert.sh"
install -m 0644 "$DEPLOY_DIR/burrow-cert.service" /etc/systemd/system/burrow-cert.service
install -m 0644 "$DEPLOY_DIR/burrow-cert.timer" /etc/systemd/system/burrow-cert.timer
install -d -m 0750 -o root -g burrow "$TLS_DIR"
systemctl daemon-reload

# --- 4. The certificate, now --------------------------------------------------
log "getting the certificate (a new one takes a minute or two: the DNS record has to propagate)"
started=$(date '+%Y-%m-%d %H:%M:%S')
if ! systemctl start burrow-cert.service; then
    # This run only, not the earlier attempts.
    journalctl -u burrow-cert.service --since "$started" --no-pager -o cat >&2 || true
    die "getting the certificate failed (log above); the portal is unchanged and still uses its current certificate"
fi
journalctl -u burrow-cert.service --since "$started" --no-pager -o cat | tail -n 3 || true

# --- 5. Point the portal at it -----------------------------------------------
set_env() { # KEY VALUE: set KEY in burrow.env unless it is already set (uncommented) to something else
    local key=$1 value=$2 current
    current=$(grep -E "^[[:space:]]*$key=" "$SVC_ENV" 2>/dev/null | tail -n1 | cut -d= -f2- | tr -d '"'"'" || true)
    if [[ "$current" == "$value" ]]; then return 0; fi
    if [[ -n "$current" ]]; then
        echo "setup-cert.sh: warning: $SVC_ENV already sets $key=$current; leaving it (the new certificate is at $value)" >&2
        return 0
    fi
    printf '%s=%s\n' "$key" "$value" >>"$SVC_ENV"
    changed=1
}
changed=0
[[ -f "$SVC_ENV" ]] || die "$SVC_ENV is missing: run deploy/install.sh"
grep -q 'Let.s Encrypt certificate (deploy/setup-cert.sh)' "$SVC_ENV" || printf '\n# Let'"'"'s Encrypt certificate (deploy/setup-cert.sh), renewed by burrow-cert.timer.\n' >>"$SVC_ENV"
set_env BURROW_TLS_CERT "$TLS_DIR/cert.pem"
set_env BURROW_TLS_KEY "$TLS_DIR/key.pem"
if [[ $changed == 1 ]] || ! journalctl -u burrow.service -b --no-pager -o cat 2>/dev/null | grep -q "TLS certificate from $TLS_DIR/cert.pem"; then
    log "restarting burrow to switch to the new certificate"
    systemctl restart burrow.service
    sleep 2
    systemctl is-active --quiet burrow.service || { journalctl -u burrow.service -n 20 --no-pager >&2; die "burrow did not start with the new certificate"; }
fi

# --- 6. Renewal ----------------------------------------------------------------
systemctl enable --now burrow-cert.timer >/dev/null
log "daily renewal enabled: $(systemctl list-timers burrow-cert.timer --no-pager --no-legend | awk '{print "next check", $1, $2, $3}')"

domains=$(set -a; . "$CERT_ENV"; echo "$CERT_DOMAINS")
echo
echo "Burrow now serves the Let's Encrypt certificate for: $domains"
echo "  Browse to a name it covers (e.g. burrow.${domains#\*.}), which must resolve to this"
echo "  server: a Cloudflare DNS record pointing at its LAN/VPN address (set to \"DNS only\","
echo "  grey cloud) or an entry in your router's or VPN's DNS. If the name you will use is not"
echo "  covered, change CERT_DOMAINS in $CERT_ENV and run this again."
echo "  Renewal log:  journalctl -u burrow-cert"
if [[ $adopted == 1 ]]; then
    echo
    echo "This was adopted from Squirrel's own setup, which is no longer used (Squirrel 0.8 sits behind"
    echo "Burrow and its installer removes the squirrel-cert timer). Once https:// works here, the"
    echo "originals can go:"
    echo "  sudo rm -rf $OLD_ENV $OLD_TLS $OLD_STATE /usr/local/lib/squirrel"
fi
