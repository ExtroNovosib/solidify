#!/bin/sh

set -eu

script_dir=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
publisher="$script_dir/publish-release.sh"

"$publisher" --help | grep -q 'vMAJOR.MINOR.PATCH'

for invalid in 0.2.0 v0 v0.2 v0.02.0 v0.2.0.1 v0.2.x; do
	if error=$("$publisher" --dry-run "$invalid" 2>&1); then
		echo "publish script accepted invalid version: $invalid" >&2
		exit 1
	fi
	echo "$error" | grep -q '^publish-release: version'
done

work_dir=$(mktemp -d "${TMPDIR:-/tmp}/solidlint-publish-test.XXXXXX")
cleanup() {
	rm -rf "$work_dir"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

rollover="$script_dir/rollover-changelog.sh"
empty_changelog="$work_dir/empty-CHANGELOG.md"
printf '# Changelog\n\n## Unreleased\n\n## v0.1.0\n\n- First release.\n' >"$empty_changelog"
if "$rollover" v0.2.0 "$empty_changelog" >/dev/null 2>&1; then
	echo "rollover accepted an empty Unreleased section" >&2
	exit 1
fi
grep -Fxq '## Unreleased' "$empty_changelog"
if grep -Fxq '## v0.2.0' "$empty_changelog"; then
	echo "failed rollover modified the changelog" >&2
	exit 1
fi

git init --bare --quiet "$work_dir/remote.git"
mkdir -p "$work_dir/repo/scripts"
cp "$publisher" "$work_dir/repo/scripts/publish-release.sh"
cp "$rollover" "$work_dir/repo/scripts/rollover-changelog.sh"
chmod +x "$work_dir/repo/scripts/publish-release.sh" "$work_dir/repo/scripts/rollover-changelog.sh"
mkdir -p "$work_dir/bin"

cat >"$work_dir/bin/go" <<'EOF'
#!/bin/sh
set -eu

[ "$1" = install ]
[ "$2" = github.com/anchore/syft/cmd/syft@v1.51.0 ]
[ -n "${GOBIN:-}" ]
mkdir -p "$GOBIN"
printf '#!/bin/sh\nexit 0\n' >"$GOBIN/syft"
chmod +x "$GOBIN/syft"
EOF
chmod +x "$work_dir/bin/go"

cat >"$work_dir/bin/goreleaser" <<'EOF'
#!/bin/sh
exit 0
EOF
chmod +x "$work_dir/bin/goreleaser"

cat >"$work_dir/repo/README.md" <<'EOF'
go install github.com/ExtroNovosib/solidify/cmd/solidlint@v0.1.0
    version: v0.1.0
make publish VERSION=v0.1.0
EOF

cat >"$work_dir/repo/CHANGELOG.md" <<'EOF'
# Changelog

## Unreleased

- Add the release rollover.

## v0.1.0

- First release.
EOF

cat >"$work_dir/repo/Makefile" <<'EOF'
.PHONY: check release-snapshot release-consumer-smoke

check:
	@if [ "$(CHANGE_DURING_CHECK)" = yes ]; then echo unexpected >late.txt; fi

release-snapshot:
	@test -n "$(GORELEASER)"
	@grep -Fxq '## $(GORELEASER_CURRENT_TAG)' CHANGELOG.md
	@command -v syft >/dev/null

release-consumer-smoke:
	@test "$(SOLIDLINT_VERSION)" = "$$(git rev-parse HEAD)"
	@test "$(SOLIDLINT_VERSION)" = "$$(git rev-parse origin/main)"
	@test "$(FAIL_SMOKE)" != yes
EOF

(
	cd "$work_dir/repo"
	unset GORELEASER SYFT RELEASE_COMMIT_MESSAGE
	export RELEASE_BRANCH=main RELEASE_REMOTE=origin
	export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
	export PATH="$work_dir/bin:/usr/bin:/bin"
	echo '.cache/' >.gitignore
	git init --quiet -b main
	git config user.name "solidlint release test"
	git config user.email "release-test@solidlint.invalid"
	git remote add origin "$work_dir/remote.git"
	git add .gitignore README.md CHANGELOG.md scripts/publish-release.sh scripts/rollover-changelog.sh
	git commit --quiet -m "initial"
	git push --quiet -u origin main
	echo "release content" >release.txt
	mkdir .plans
	echo local >.plans/private.md
	git add .plans/private.md
	if ./scripts/publish-release.sh --yes v0.2.0 >"$work_dir/staged" 2>&1; then
		echo "publisher accepted a staged private plan" >&2
		exit 1
	fi
	grep -q 'staged.*.plans' "$work_dir/staged"
	git show :.plans/private.md | grep -Fxq local
	git restore --staged .plans/private.md
	dry_run=$(PATH="$work_dir/bin:$PATH" ./scripts/publish-release.sh --dry-run v0.2.0)
	printf '%s\n' "$dry_run" | grep -Fq 'Would move CHANGELOG.md Unreleased entries under v0.2.0'
	grep -Fq -- '- Add the release rollover.' CHANGELOG.md
	if grep -Fxq '## v0.2.0' CHANGELOG.md; then
		echo "dry run modified CHANGELOG.md" >&2
		exit 1
	fi
	if printf 'n\n' | ./scripts/publish-release.sh v0.2.0 >"$work_dir/cancelled" 2>&1; then
		echo "publisher ignored cancellation" >&2
		exit 1
	fi
	grep -q 'release cancelled' "$work_dir/cancelled"
	git diff --quiet -- README.md CHANGELOG.md
	if CHANGE_DURING_CHECK=yes ./scripts/publish-release.sh --yes v0.2.0 >"$work_dir/drift" 2>&1; then
		echo "publisher accepted an unqualified file" >&2
		exit 1
	fi
	grep -q 'changed during qualification' "$work_dir/drift"
	test -f late.txt
	git diff --cached --quiet
	test "$(git rev-parse HEAD)" = "$(git rev-parse origin/main)"
	git diff --quiet -- README.md CHANGELOG.md
	rm late.txt
	./scripts/publish-release.sh --yes v0.2.0 >/dev/null
	[ -x .cache/release-tools/syft ]
	grep -Fq 'cmd/solidlint@v0.2.0' README.md
	grep -Fq 'version: v0.2.0' README.md
	grep -Fq 'VERSION=v0.2.0' README.md
	expected_changelog=$(printf '# Changelog\n\n## Unreleased\n\n## v0.2.0\n\n- Add the release rollover.\n\n## v0.1.0\n\n- First release.')
	[ "$(cat CHANGELOG.md)" = "$expected_changelog" ] || {
		echo "unexpected CHANGELOG.md after release:" >&2
		cat CHANGELOG.md >&2
		exit 1
	}
	git show --name-only --format= HEAD | grep -Fxq CHANGELOG.md
	[ "$(git status --porcelain -uall)" = "?? .plans/private.md" ]
	[ "$(cat .plans/private.md)" = local ]
	[ -z "$(git ls-tree -r v0.2.0 -- .plans)" ]
	[ "$(git rev-parse 'v0.2.0^{}')" = "$(git rev-parse HEAD)" ]
	[ "$(git log -1 --format=%s)" = "Release solidlint v0.2.0" ]
	sed 's/^## Unreleased$/## Unreleased\
\
- Next fix./' CHANGELOG.md >next.md
	mv next.md CHANGELOG.md
	if FAIL_SMOKE=yes ./scripts/publish-release.sh --yes v0.2.1 >"$work_dir/smoke" 2>&1; then
		echo "publisher ignored failed consumer smoke" >&2
		exit 1
	fi
	[ "$(git log -1 --format=%s origin/main)" = "Release solidlint v0.2.1" ]
	[ -z "$(git tag --list v0.2.1)" ]
	[ -z "$(git ls-remote --tags origin refs/tags/v0.2.1)" ]
)

git --git-dir="$work_dir/remote.git" rev-parse --verify refs/heads/main >/dev/null
git --git-dir="$work_dir/remote.git" rev-parse --verify refs/tags/v0.2.0 >/dev/null

echo "publish release tests passed"
