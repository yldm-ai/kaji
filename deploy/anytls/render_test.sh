#!/usr/bin/env bash
# Tests render.sh. With KAJI_SING_BOX=/path/to/sing-box that program checks the configuration too.
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/render.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT

fail() {
  echo "$*" >&2
  exit 1
}

"$script" --server home.example.com:443 --listen-port 8443 --daemon 192.168.1.10:6767 --out "$dir/a" > "$dir/output"
config=$dir/a/config.json
password=$(jq -r '.inbounds[0].users[0].password' "$config")
pin=$(openssl x509 -in "$dir/a/cert.pem" -outform der | sha256sum | cut -d' ' -f1)
[[ $password =~ ^[0-9a-f]{64}$ ]] || fail "the password is weak"
[[ $(< "$dir/a/link.txt") == "anytls://$password@home.example.com:443/?daemon=192.168.1.10:6767&pinSHA256=$pin" ]] || fail "wrong link"
! grep -q "$password" "$dir/output" || fail "the password is printed"
[[ $(jq -r '.inbounds[0].listen_port' "$config") == 8443 ]] || fail "wrong port"
jq -e '.route.rules == [{network: "tcp", ip_cidr: ["192.168.1.10/32"], port: 6767, action: "route", outbound: "direct"}, {action: "reject"}]' "$config" > /dev/null || fail "more than the daemon is open"
[[ -z $(find "$dir/a" -type f -perm /077) ]] || fail "others can read the files"

# refuse NAME OPTION...: render.sh has to stop and write nothing.
refuse() {
  local name=$1
  shift
  if "$script" --out "$dir/b" "$@" > /dev/null 2>&1 || [[ -e $dir/b ]]; then
    fail "$name was accepted"
  fi
}
for daemon in 127.0.0.1:6767 127.1.2.3:6767 0.0.0.0:6767 localhost:6767 home-server:6767 192.168.1.256:6767 192.168.1.10 192.168.1.10:0 192.168.1.10:70000; do
  refuse "--daemon $daemon" --server home.example.com:8443 --daemon "$daemon"
done
refuse 'a server without a port' --server home.example.com --daemon 192.168.1.10:6767
refuse 'a missing daemon' --server home.example.com:8443

if "$script" --server home.example.com:8443 --daemon 192.168.1.10:6767 --out "$dir/a" > /dev/null 2>&1; then
  fail "existing files were replaced"
fi
[[ $(jq -r '.inbounds[0].users[0].password' "$config") == "$password" ]] || fail "the password changed"

if [[ -n ${KAJI_SING_BOX:-} ]]; then
  jq --arg dir "$dir/a" '.inbounds[0].tls |= (.certificate_path = $dir + "/cert.pem" | .key_path = $dir + "/key.pem")' "$config" > "$dir/check.json"
  "$KAJI_SING_BOX" check -c "$dir/check.json"
fi
echo ok
