#!/usr/bin/env bash
# Exercise the release download contract offline, including finding exit 1.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
export GITHUB_EVENT_NAME=push GITHUB_ACTION_PATH="$root"
export SOLID_MODE=auto SOLID_ANNOTATIONS=true SOLID_NEW_FROM='' SOLID_FORK=false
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

# Use the action checkout as a consumer would. The fixture has one old and
# one new finding. Neither changes in the host checkout nor v0.6 flags leak in.
mkdir "$tmp/consumer"
cd "$tmp/consumer"
git init -q
printf 'module example.com/consumer\n\ngo 1.26.0\n' >go.mod
printf 'package sample\ntype Old interface{ A();B();C();D();E();F();G();H();I() }\n' >old.go
git add .
git -c user.name=Lint -c user.email=lint@example.com commit -qm base
sed 's/type Old/type Added/' old.go >new.go
export SOLID_VERSION=source SOLID_TARGET=./... SOLID_PROFILE='' SOLID_SARIF=true
export GITHUB_WORKSPACE="$PWD"
export GITHUB_EVENT_NAME=pull_request
SOLID_PR_BASE=$(git rev-parse HEAD)
export SOLID_PR_BASE
: >"$GITHUB_OUTPUT"
bash "$root/scripts/action.sh" >"$tmp/annotations"
grep -q '::warning file=new.go,' "$tmp/annotations"
if grep -q 'file=old.go' "$tmp/annotations"; then echo "Base finding leaked into a PR" >&2; exit 1; fi
grep -qx 'status=1' "$GITHUB_OUTPUT"
grep -q 'SOLID-I/fat-interface' "$(sed -n 's/^sarif=//p' "$GITHUB_OUTPUT")"
: >"$GITHUB_OUTPUT"
SOLID_FORK=true SOLID_ANNOTATIONS=false bash "$root/scripts/action.sh" >"$tmp/fork"
grep -q '::warning file=new.go,' "$tmp/fork"
[[ "$(cat "$GITHUB_OUTPUT")" == status=1 ]]
: >"$GITHUB_OUTPUT"
GITHUB_EVENT_NAME=push SOLID_SARIF=false bash "$root/scripts/action.sh" >"$tmp/push"
grep -q '::warning file=old.go,' "$tmp/push"
grep -q '::warning file=new.go,' "$tmp/push"
grep -qx 'status=1' "$GITHUB_OUTPUT"
: >"$GITHUB_OUTPUT"
if SOLID_NEW_FROM=unknown bash "$root/scripts/action.sh" >"$tmp/missing" 2>&1; then exit 1; fi
grep -q 'fetch-depth: 0' "$tmp/missing"
if SOLID_MODE=full SOLID_NEW_FROM=HEAD bash "$root/scripts/action.sh" 2>/dev/null; then exit 1; fi
if SOLID_PR_BASE='' bash "$root/scripts/action.sh" 2>/dev/null; then exit 1; fi
[[ ! -s "$GITHUB_OUTPUT" ]]
