#!/usr/bin/env bash
# The parts of the tests of the clients, with stand-ins for Go and gotestsum.
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/test-clients.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
mkdir -p "$dir/bin" "$dir/kaji/.github/scripts"
cp "$script" "$dir/kaji/.github/scripts/"
module=github.com/yldm-ai/kaji/apps
packages=("$module" "$module/ade" "$module/ade/internal/shell" "$module/companion" "$module/internal/state" "$module/internal/ui/desktop" "$module/muse" "$module/studio" "$module/studio/internal/shell")
printf '%s\n' "${packages[@]}" > "$dir/all"
export ALL="$dir/all"
cat > "$dir/bin/go" <<'G'
#!/usr/bin/env bash
case "$1" in
  list) cat "$ALL" ;;
  install)
    printf '#!/usr/bin/env bash\nfor arg; do case "$arg" in --packages=*) echo "${arg#--packages=}" ;; esac; done\n' > "$GOBIN/gotestsum"
    chmod +x "$GOBIN/gotestsum"
    ;;
esac
G
printf '#!/usr/bin/env bash\n' > "$dir/bin/make"
chmod +x "$dir/bin"/*
export PATH="$dir/bin:$PATH"
part() { "$dir/kaji/.github/scripts/test-clients.sh" "$1"; }

for name in ade studio shared others; do part "$name"; done | sort > "$dir/tested"
if ! diff "$dir/all" "$dir/tested"; then echo "the parts together do not test each package once" >&2; exit 1; fi
# A client is released after its own part and shared. The package of all clients loads the nsgo.yaml of each, which a build needs.
for name in "$module" "$module/internal/state"; do
  if ! grep -qxF "$name" <<< "$(part shared)"; then echo "$name is not in shared" >&2; exit 1; fi
done
if [[ "$(part ade)" != "$module/ade"$'\n'"$module/ade/internal/shell" ]]; then echo "ade tests $(part ade)" >&2; exit 1; fi

# A slow package is tested by several processes, which together have each of its tests once.
mkdir -p "$dir/kaji/apps/ade"
for i in $(seq 1 10); do printf 'func Test%s(t *testing.T) {\n}\n' "$i"; done > "$dir/kaji/apps/ade/a_test.go"
cat > "$dir/bin/go" <<'G'
#!/usr/bin/env bash
case "$1" in
  list) cat "$ALL" ;;
  install)
    printf '#!/usr/bin/env bash\necho "$*" >> "$RUNS"\n[[ -z "${FAILS:-}" || "$*" != *"$FAILS"* ]]\n' > "$GOBIN/gotestsum"
    chmod +x "$GOBIN/gotestsum"
    ;;
esac
G
export RUNS="$dir/runs"
part ade
grep -oE -- '-run [^ ]+' "$RUNS" | grep -oE 'Test[0-9]+' | sort > "$dir/named"
grep -oE -- '-skip [^ ]+' "$RUNS" | grep -oE 'Test[0-9]+' | sort > "$dir/skipped"
if [[ $(grep -c "packages=$module/ade " "$RUNS") != 4 || $(wc -l < "$dir/named") -lt 7 ]] || ! diff "$dir/named" "$dir/skipped" || [[ -n "$(uniq -d "$dir/named")" ]]; then
  echo "the tests of ade are not divided:" >&2; cat "$RUNS" >&2; exit 1
fi
if FAILS='-run ^(Test10' part ade || FAILS=-skip part ade; then echo "a failure in one process does not fail the part" >&2; exit 1; fi
