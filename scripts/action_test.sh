#!/usr/bin/env bash
# Exercise the release download contract offline, including finding exit 1.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
export RUNNER_TEMP="$tmp" GITHUB_OUTPUT="$tmp/outputs"
export SOLID_VERSION=v0.6.0 SOLID_PROFILE=stable SOLID_BASELINE='' SOLID_CACHE=true SOLID_FAIL=true
export SOLID_SARIF=true SOLID_TARGET="$root/testdata/violations"
mkdir "$tmp/fixture"
cat >"$tmp/fixture/curl" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
target="${!#}"
case "$target" in
  solidlint_0.6.0_*.tar.gz) cp "$RUNNER_TEMP/archive.tar.gz" "$target" ;;
  checksums.txt)
    if command -v sha256sum >/dev/null; then
      sha256sum solidlint_*.tar.gz >checksums.txt
    else
      shasum -a 256 solidlint_*.tar.gz >checksums.txt
    fi
    if [[ -n "${INVALID_CHECKSUM:-}" ]]; then echo changed >>solidlint_*.tar.gz; fi ;;
  *) exit 2 ;;
esac
STUB
chmod +x "$tmp/fixture/curl"
export PATH="$tmp/fixture:$PATH"
cd "$root"
go build -o "$tmp/solidlint" ./cmd/solidlint
tar -czf "$tmp/archive.tar.gz" -C "$tmp" solidlint
bash scripts/action.sh
grep -qx 'status=1' "$GITHUB_OUTPUT"
grep -q 'SOLID-I/fat-interface' "$(sed -n 's/^sarif=//p' "$GITHUB_OUTPUT")"
: >"$GITHUB_OUTPUT"
SOLID_SARIF=false SOLID_TARGET="$root/testdata/clean" bash scripts/action.sh
grep -qx 'status=0' "$GITHUB_OUTPUT"
: >"$GITHUB_OUTPUT"
if INVALID_CHECKSUM=1 bash scripts/action.sh; then echo "Bad checksum was accepted" >&2; exit 1; fi
[[ ! -s "$GITHUB_OUTPUT" ]]
