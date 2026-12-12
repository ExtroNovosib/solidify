#!/usr/bin/env bash
set -euo pipefail

SOLID_MODE=${SOLID_MODE:-auto}
SOLID_ANNOTATIONS=${SOLID_ANNOTATIONS:-true}
SOLID_NEW_FROM=${SOLID_NEW_FROM:-}
case "$SOLID_MODE" in
  auto|new) ;;
  full) [[ -z "$SOLID_NEW_FROM" ]] || { echo "full mode conflicts with new-from" >&2; exit 2; } ;;
  *) echo "Expected mode auto, new or full" >&2; exit 2 ;;
esac
[[ "$SOLID_VERSION" == source || "$SOLID_VERSION" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "Expected source or a vX.Y.Z release" >&2; exit 2; }
for setting in "$SOLID_CACHE" "$SOLID_SARIF" "$SOLID_FAIL" "$SOLID_ANNOTATIONS"; do
  [[ "$setting" == true || "$setting" == false ]] || { echo "Expected true or false" >&2; exit 2; }
done
[[ -n "$SOLID_TARGET" ]] || { echo "A scan target is required" >&2; exit 2; }
if [[ "${GITHUB_EVENT_NAME:-}" == pull_request ]]; then
  if [[ "${SOLID_FORK:-false}" == true ]]; then
    SOLID_SARIF=false
    SOLID_ANNOTATIONS=true
  fi
  if [[ "$SOLID_MODE" != full && -z "$SOLID_NEW_FROM" ]]; then
    SOLID_NEW_FROM=${SOLID_PR_BASE:-}
    [[ "$SOLID_NEW_FROM" =~ ^[0-9a-f]{40,64}$ ]] || { echo "Missing or invalid pull request base SHA" >&2; exit 2; }
  fi
fi
if [[ -n "$SOLID_NEW_FROM" ]]; then
  if ! git rev-parse --verify --quiet --end-of-options "$SOLID_NEW_FROM^{commit}" >/dev/null; then
    echo "Missing comparison revision. Set fetch-depth: 0 in actions/checkout or fetch the base before running solidlint." >&2
    exit 2
  fi
fi

dest=$(mktemp -d "$RUNNER_TEMP/solidlint.XXXXXXXX")
if [[ "$SOLID_VERSION" == source ]]; then
  # Build from the trusted action checkout, independently of the caller's go.work.
  (cd "${GITHUB_ACTION_PATH:?}" && GOWORK=off go build -mod=readonly -buildvcs=false -o "$dest/solidlint" ./cmd/solidlint)
else
  case "$(uname -s)" in
    Linux) platform=linux ;;
    Darwin) platform=darwin ;;
    *) echo "Use a Linux or macOS runner" >&2; exit 2 ;;
  esac
  case "$(uname -m)" in
    arm64|aarch64) arch=arm64 ;;
    x86_64) arch=amd64 ;;
    *) echo "Unsupported runner architecture" >&2; exit 2 ;;
  esac

  archive="solidlint_${SOLID_VERSION#v}_${platform}_${arch}.tar.gz"
  url="https://github.com/ExtroNovosib/solidify/releases/download/$SOLID_VERSION"
  (
    cd "$dest"
    for file in "$archive" checksums.txt; do
      curl -fsSL --retry 3 --proto '=https' --proto-redir '=https' "$url/$file" -o "$file"
    done
    awk -v file="$archive" '$2 == file { print; hits++ } END { exit hits != 1 }' checksums.txt >expected.sha256
    if command -v sha256sum >/dev/null; then
      sha256sum -c expected.sha256
    else
      shasum -a 256 -c expected.sha256
    fi
    tar -xzf "$archive" solidlint
  )
fi
args=(check "-cache=$SOLID_CACHE" "-cache-dir=$RUNNER_TEMP/solidlint-cache" "-fail=$SOLID_FAIL")
if [[ -n "$SOLID_PROFILE" ]]; then args+=("-profile=$SOLID_PROFILE"); fi
if [[ -n "$SOLID_BASELINE" ]]; then args+=("-baseline=$SOLID_BASELINE"); fi
if [[ -n "$SOLID_NEW_FROM" ]]; then args+=("-new-from=$SOLID_NEW_FROM"); fi
status=0
# v0.6.0 only supports one report per scan. Keep explicit old pins usable.
if [[ "$SOLID_VERSION" == v0.[0-6].* ]]; then
  if [[ -n "$SOLID_NEW_FROM" ]]; then
    echo "This release lacks -new-from. Use version: source or mode: full." >&2
    exit 2
  fi
  "$dest/solidlint" "${args[@]}" -- "$SOLID_TARGET" || status=$?
  if [[ "$SOLID_SARIF" == true && $status -le 1 ]]; then
    "$dest/solidlint" "${args[@]}" -fail=false -format=sarif -- "$SOLID_TARGET" >"$dest/report.sarif"
  fi
else
  if [[ "$SOLID_ANNOTATIONS" == true ]]; then args+=(-format=github); fi
  if [[ "$SOLID_SARIF" == true ]]; then args+=("-sarif-out=$dest/report.sarif"); fi
  "$dest/solidlint" "${args[@]}" -- "$SOLID_TARGET" || status=$?
fi
if [[ "$SOLID_SARIF" == true && $status -le 1 && -s "$dest/report.sarif" ]]; then
  echo "sarif=$dest/report.sarif" >>"$GITHUB_OUTPUT"
fi
if [[ $status -gt 1 ]]; then exit "$status"; fi
echo "status=$status" >>"$GITHUB_OUTPUT"
