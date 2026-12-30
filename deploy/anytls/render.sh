#!/usr/bin/env bash
# Writes what sing-box on the computer of a Kaji daemon needs to lead other computers to that daemon: config.json, a certificate with its key, and link.txt, which holds the AnyTLS password. README.md says how to use them.
#
#   deploy/anytls/render.sh --server home.example.com:8443 --daemon 192.168.1.10:6767 --out DIR [--listen-port 8443]
set -euo pipefail

stop() {
  echo "render.sh: $*" >&2
  exit 1
}

server='' daemon='' out='' listen_port=''
while [[ $# -gt 0 ]]; do
  [[ $# -ge 2 ]] || stop "$1 needs a value"
  case $1 in
    --server) server=$2 ;;
    --daemon) daemon=$2 ;;
    --out) out=$2 ;;
    --listen-port) listen_port=$2 ;;
    *) stop "unknown option $1" ;;
  esac
  shift 2
done
[[ -n $server && -n $daemon && -n $out ]] || stop "--server, --daemon and --out are required"

port() {
  [[ $1 =~ ^[1-9][0-9]{0,4}$ ]] && (($1 <= 65535))
}

[[ $server =~ ^[A-Za-z0-9.-]+:[0-9]+$ ]] || stop "--server must be name:port or IPv4:port"
server_name=${server%:*}
port "${server##*:}" || stop "--server must be name:port or IPv4:port"
listen_port=${listen_port:-${server##*:}}
port "$listen_port" || stop "--listen-port is not a port"

# The rule below compares addresses, so a name would never match it.
octet='(0|[1-9][0-9]{0,2})'
[[ $daemon =~ ^$octet\.$octet\.$octet\.$octet:([0-9]+)$ ]] || stop "--daemon must be IPv4:port"
for n in "${BASH_REMATCH[@]:1:4}"; do
  ((n <= 255)) || stop "--daemon must be IPv4:port"
done
first=${BASH_REMATCH[1]}
port "${BASH_REMATCH[5]}" || stop "--daemon must be IPv4:port"
daemon_ip=${daemon%:*} daemon_port=${daemon##*:}
# A daemon without a password takes whoever comes from the loopback interface for its owner, so the AnyTLS password alone would open it.
((first != 127 && first != 0)) || stop "--daemon must be the LAN address of the computer: over $daemon_ip everybody with the AnyTLS password would own the daemon"

for tool in openssl jq; do
  command -v "$tool" > /dev/null || stop "$tool is required"
done

umask 077
mkdir -p "$out"
for file in config.json cert.pem key.pem link.txt; do
  # A new password or certificate cuts off everybody who has the old link.
  [[ ! -e $out/$file ]] || stop "$out/$file exists already"
done

password=$(openssl rand -hex 32)
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 3650 -subj "/CN=${server_name:0:64}" \
  -keyout "$out/key.pem" -out "$out/cert.pem" 2> /dev/null || stop "openssl could not make the certificate"
pin=$(openssl x509 -in "$out/cert.pem" -noout -fingerprint -sha256 | sed 's/.*=//; s/://g' | tr 'A-F' 'a-f')

# The password goes through the environment, where other users do not see it.
password=$password jq -n --arg ip "$daemon_ip/32" --argjson port "$daemon_port" --argjson listen "$listen_port" '{
  log: {level: "info", timestamp: true},
  inbounds: [{
    type: "anytls", tag: "anytls-in", listen: "::", listen_port: $listen,
    users: [{name: "kaji", password: env.password}],
    tls: {enabled: true, certificate_path: "/etc/sing-box/cert.pem", key_path: "/etc/sing-box/key.pem"}
  }],
  outbounds: [{type: "direct", tag: "direct"}],
  route: {
    rules: [
      {network: "tcp", ip_cidr: [$ip], port: $port, action: "route", outbound: "direct"},
      {action: "reject"}
    ],
    final: "direct"
  }
}' > "$out/config.json"
printf 'anytls://%s@%s/?daemon=%s&pinSHA256=%s\n' "$password" "$server" "$daemon" "$pin" > "$out/link.txt"
echo "Wrote config.json, cert.pem, key.pem and link.txt to $out. link.txt and key.pem are secrets."
