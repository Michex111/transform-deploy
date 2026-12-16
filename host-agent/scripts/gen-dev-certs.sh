#!/usr/bin/env bash
# Development certificates for mTLS between the agent and a control plane.
#
#   scripts/gen-dev-certs.sh [OUT_DIR] [AGENT_ID]
#
# Writes into OUT_DIR (default ./dev-certs):
#   ca.pem / ca.key            private CA that signs both sides
#   server.pem / server.key    control plane (SAN: localhost, 127.0.0.1)
#   agent.pem  / agent.key     agent client certificate (CN = AGENT_ID)
#
# Not for production: the CA key sits next to the leaf keys and lives 10 years.
# Existing files are never overwritten; delete the directory to start over.
set -euo pipefail

out="${1:-./dev-certs}"
agent_id="${2:-dev-agent}"
days=3650

if [[ -e "$out/ca.pem" ]]; then
  echo "$out/ca.pem already exists; leaving $out untouched (delete it to regenerate)" >&2
  exit 0
fi

mkdir -p "$out"
chmod 700 "$out"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

key() { openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:prime256v1 -out "$1" 2>/dev/null; }

# CA. Extensions come from an explicit config: on OpenSSL 1.1.x `req -x509`
# already applies the system default CA extensions, so passing them again with
# -addext would duplicate them and yield an invalid certificate.
cat >"$work/ca.cnf" <<CNF
[req]
distinguished_name = dn
prompt = no
x509_extensions = v3_ca
[dn]
CN = transform-dev-ca
[v3_ca]
basicConstraints = critical,CA:TRUE
keyUsage = critical,keyCertSign,cRLSign
subjectKeyIdentifier = hash
CNF
key "$out/ca.key"
openssl req -x509 -new -key "$out/ca.key" -sha256 -days "$days" -config "$work/ca.cnf" -out "$out/ca.pem"

# leaf NAME SUBJECT EXTENDED_KEY_USAGE SAN_LINE
leaf() {
  local name="$1" subject="$2" eku="$3" san="$4"
  key "$out/$name.key"
  openssl req -new -key "$out/$name.key" -subj "$subject" -out "$work/$name.csr"
  {
    echo "basicConstraints=critical,CA:FALSE"
    echo "keyUsage=critical,digitalSignature"
    echo "authorityKeyIdentifier=keyid"
    echo "extendedKeyUsage=$eku"
    [[ -n "$san" ]] && echo "subjectAltName=$san"
  } >"$work/$name.ext"
  openssl x509 -req -in "$work/$name.csr" -CA "$out/ca.pem" -CAkey "$out/ca.key" -CAcreateserial \
    -CAserial "$work/ca.srl" -sha256 -days "$days" -extfile "$work/$name.ext" -out "$out/$name.pem" 2>/dev/null
}

leaf server "/CN=transform-control-plane" serverAuth "DNS:localhost,IP:127.0.0.1"
leaf agent "/CN=$agent_id" clientAuth "DNS:$agent_id"

chmod 600 "$out"/*.key
chmod 644 "$out"/*.pem
echo "wrote CA, server and agent certificates to $out (agent CN: $agent_id)"
