#!/usr/bin/env bash
set -euo pipefail

[[ "$SOLID_VERSION" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "Expected a vX.Y.Z release" >&2; exit 2; }
for setting in "$SOLID_CACHE" "$SOLID_SARIF" "$SOLID_FAIL"; do
  [[ "$setting" == true || "$setting" == false ]] || { echo "Expected true or false" >&2; exit 2; }
done
[[ -n "$SOLID_TARGET" ]] || { echo "A scan target is required" >&2; exit 2; }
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

dest=$(mktemp -d "$RUNNER_TEMP/solidlint.XXXXXXXX")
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
args=(check "-cache=$SOLID_CACHE" "-cache-dir=$RUNNER_TEMP/solidlint-cache" "-fail=$SOLID_FAIL")
if [[ -n "$SOLID_PROFILE" ]]; then args+=("-profile=$SOLID_PROFILE"); fi
if [[ -n "$SOLID_BASELINE" ]]; then args+=("-baseline=$SOLID_BASELINE"); fi
status=0
if [[ "$SOLID_SARIF" == true ]]; then
  "$dest/solidlint" "${args[@]}" -format=sarif -- "$SOLID_TARGET" >"$dest/report.sarif" || status=$?
  if [[ $status -le 1 && -s "$dest/report.sarif" ]]; then
    echo "sarif=$dest/report.sarif" >>"$GITHUB_OUTPUT"
  fi
else
  "$dest/solidlint" "${args[@]}" -- "$SOLID_TARGET" || status=$?
fi
if [[ $status -gt 1 ]]; then exit "$status"; fi
echo "status=$status" >>"$GITHUB_OUTPUT"
