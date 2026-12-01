#!/usr/bin/env bash
# Get or renew Burrow's HTTPS certificate from Let's Encrypt, proving the
# domain with a DNS-01 challenge through Cloudflare's API (so the server
# never has to be reachable from the internet), and put it where the
# service reads it.
#
# Run by burrow-cert.service (daily, from burrow-cert.timer), which
# supplies the configuration from /etc/burrow/cert.env:
#   CERT_DOMAINS        names the certificate covers, space separated
#                       (e.g. "*.example.com": a wildcard keeps the server's
#                       own name out of the public certificate logs)
#   CERT_EMAIL          the Let's Encrypt account address (expiry warnings)
#   CF_DNS_API_TOKEN    Cloudflare API token: Zone > Zone > Read and
#                       Zone > DNS > Edit, for the domain's zone only
#   CERT_STAGING        1 = Let's Encrypt's staging service (for trying the
#                       setup out: its certificates are not trusted)
#
# lego's state (account key, issued certificates) is in /var/lib/burrow-cert.
# The certificate it gets is installed as /etc/burrow/tls/cert.pem and
# key.pem (root:burrow, 0640) only when it changed; the running service
# notices the new files within a minute and serves them, without a restart.
# A certificate is renewed once it has 30 days or fewer left (they last 90).
set -euo pipefail

LEGO_DIR=${STATE_DIRECTORY:-/var/lib/burrow-cert}
# lego creates its data directory (default ./.lego) whenever it starts, even
# for a help command; the service runs in / on a read-only file system.
export LEGO_PATH=$LEGO_DIR
OUT_DIR=${BURROW_CERT_OUT:-/etc/burrow/tls}   # override for testing only
SVC_GROUP=burrow
PROD=https://acme-v02.api.letsencrypt.org/directory
STAGING=https://acme-staging-v02.api.letsencrypt.org/directory

die() { echo "burrow-cert: $*" >&2; exit 1; }

# The lego deploy/setup-cert.sh builds (Debian's package lacks the Cloudflare
# provider); LEGO overrides it.
LEGO=${LEGO:-/usr/local/lib/burrow/lego}
[[ -x "$LEGO" ]] || die "$LEGO not found: run deploy/setup-cert.sh, which builds it"
if ! out=$("$LEGO" dnshelp -c cloudflare 2>&1); then
    die "$LEGO cannot do Cloudflare DNS: $out"
fi
[[ -n "${CERT_DOMAINS:-}" ]] || die "CERT_DOMAINS is not set (see /etc/burrow/cert.env)"
[[ -n "${CERT_EMAIL:-}" ]] || die "CERT_EMAIL is not set (see /etc/burrow/cert.env)"
[[ -n "${CF_DNS_API_TOKEN:-}" ]] || die "CF_DNS_API_TOKEN is not set (see /etc/burrow/cert.env)"
export CF_DNS_API_TOKEN

server=$PROD
[[ "${CERT_STAGING:-}" == 1 ]] && server=$STAGING

read -ra domains <<<"$CERT_DOMAINS"   # no globbing of "*.example.com"
args=(--path "$LEGO_DIR" --server "$server" --email "$CERT_EMAIL" --accept-tos
      --key-type ec256 --dns cloudflare
      # Check the challenge record on public resolvers: a LAN resolver that
      # answers for the domain itself (split DNS) would never show it.
      --dns.resolvers 1.1.1.1:53 --dns.resolvers 1.0.0.1:53
      # No propagation check of our own: lego's checks send non-recursive
      # queries, and some networks and VPNs (Mullvad among them) send all
      # port-53 traffic to their own resolver, which answers those with
      # REFUSED. Cloudflare publishes the record within seconds; wait a
      # minute, then Let's Encrypt checks it from its own servers.
      --dns.propagation-wait 60s)
for d in "${domains[@]}"; do args+=(--domains "$d"); done

# lego names its files after the first domain, with "*" written as "_".
base=${domains[0]//\*/_}
crt=$LEGO_DIR/certificates/$base.crt
key=$LEGO_DIR/certificates/$base.key

# A renewal is only right for the same names from the same service; anything
# else (first run, names or staging changed) asks for a new certificate.
want="$server ${domains[*]}"
have=$(cat "$LEGO_DIR/requested" 2>/dev/null || true)
if [[ -f "$crt" && "$have" == "$want" ]]; then
    "$LEGO" "${args[@]}" renew --days 30
else
    echo "burrow-cert: requesting a certificate for ${domains[*]} from $server"
    "$LEGO" "${args[@]}" run
    printf '%s\n' "$want" >"$LEGO_DIR/requested"
fi

[[ -f "$crt" && -f "$key" ]] || die "lego finished but $crt / $key are missing"

if cmp -s "$crt" "$OUT_DIR/cert.pem" && cmp -s "$key" "$OUT_DIR/key.pem"; then
    echo "burrow-cert: certificate unchanged: $(openssl x509 -noout -enddate -in "$crt" 2>/dev/null || true)"
    exit 0
fi

install -d -m 0750 -o root -g "$SVC_GROUP" "$OUT_DIR"
# Each file is written beside its final name and renamed into place, so the
# service never reads a half-written one; it keeps the old pair until both
# new files load together.
install -m 0640 -o root -g "$SVC_GROUP" "$key" "$OUT_DIR/.key.pem.new"
install -m 0640 -o root -g "$SVC_GROUP" "$crt" "$OUT_DIR/.cert.pem.new"
mv -f "$OUT_DIR/.key.pem.new" "$OUT_DIR/key.pem"
mv -f "$OUT_DIR/.cert.pem.new" "$OUT_DIR/cert.pem"
echo "burrow-cert: installed a new certificate in $OUT_DIR: $(openssl x509 -noout -subject -enddate -in "$OUT_DIR/cert.pem" 2>/dev/null | tr '\n' ' ' || true)"
