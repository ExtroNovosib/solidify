# Using solidlint locally and in CI

These commands describe the current checkout. Build it with
`go build -o ./bin/solidlint ./cmd/solidlint`. Examples assume the resulting
binary is on `PATH`. The pinned v0.6.0 release predates these workflow commands.

## Start a project

```sh
solidlint init
solidlint doctor ./...
solidlint check -fail=false ./...
```

`init` writes the same stable configuration as `config init`. Use `-dir` to
choose a project. Generation is non-interactive. Existing destinations stop the
operation before writing files unless you specify `-force`. Integration targets
keep an existing `.solidlint.yml` or `.solidify.yml`. Review generated files
before committing, especially in repositories that already have CI jobs.

| Command | Generated files | Next step |
|---|---|---|
| `solidlint init` | `.solidlint.yml`, or the existing legacy name with `-force` | Adjust the stable defaults |
| `solidlint init -target=github` | `.github/workflows/solidlint.yml` | Review code-scanning permissions |
| `solidlint init -target=gitlab` | `.gitlab-ci.yml` | Review the JSON job artifact |
| `solidlint init -target=pre-commit` | `.pre-commit-config.yaml` | Install solidlint on PATH and run `pre-commit install` |
| `solidlint init -target=make` | `solidlint.mk` | Run `make -f solidlint.mk solidlint` or include it in the Makefile |
| `solidlint init -target=golangci` | `.custom-gcl.yml` and `.golangci.yml` | Build the custom executable as described in the README |

The standalone CI templates pin v0.6.0 and only use flags available in that
release. Upgrade the pin when you adopt newer commands. The GolangCI target
only creates plugin files. Its settings are independent of CLI configuration.

`doctor` resolves the policy and runs a diagnostic scan. It lists the Go and
optional GolangCI executables, the selected profile, checks available to the
module plugin, CLI-only checks, incomplete type information and configuration
warnings. Use `-format=json` for scripts. The stable profile has seven CLI
checks. Six work in the plugin. `SOLID-O/type-dispatch` needs the CLI.
Missing Go, conflicting configuration or failed analysis exits 2. Advisory
diagnostics and ordinary findings do not fail this command. Use `-analysis=types`
to require complete types.

## Scan once and publish several reports

```sh
solidlint check ./... -group-by=package \
  -json-out reports/findings.json \
  -sarif-out reports/findings.sarif \
  -stats-out reports/stats.json
```

Flags can precede or follow targets. Use `--` before literal paths that look
like flags. Output files must have distinct names. Parent directories are
created as needed. Each report replaces its destination only after successful
encoding. Canonical JSON and SARIF share the filtered findings, severity and
fingerprints used for the exit status. Stats describe execution before baseline
and Git fingerprint filtering. A finding exit of 1 still writes the reports.
An invalid policy, analysis failure or report write error exits 2.
Existing baseline freshness and expiration error policies can stop the run
before rendering.

Use `-format=github` for workflow annotations or `-format=markdown` for a job
summary. `-group-by=package` groups text and Markdown by Go import path. The
default text output is unchanged.

```sh
solidlint stats -timings -format=json ./... >stats.json
solidlint check -timings -cache-debug -fail=false ./...
```

`-timings` writes a `timings_ns` JSON object to stderr. Durations use
nanoseconds. `LoadAndTypes` includes package discovery, parsing and type
checking in the same `go/packages` call. `SourceHash` captures hashing inside
that load. `FilePolicy` includes any type rebuilding after exclusions.
`CacheLookup` includes cache validation and can overlap `CacheHash`. `Checks`
sums work per runner group on misses. It excludes hits. `Suppressions` and
`Render` time filtering and output. Parallel worker time can exceed elapsed
time. These counters do not change the default stats JSON. In cache diagnostics
`source_reads` counts additional file reads by the cache, excluding reads by
the Go loader.

## Review a change

```sh
solidlint check -changed-from=origin/main ./...
solidlint stats -changed-from=HEAD -format=json ./...
solidlint check -new-from=origin/main ./...
```

Choose one Git mode. Both compare the named commit directly with your current
working tree, including staged and unstaged edits. Supply a merge base yourself
if that is the comparison you need. Fetch the revision in shallow CI checkouts.

* **Affected packages**. `-changed-from` narrows package checks to changed
  sources and their transitive importers. It includes untracked, non-ignored
  files. It still loads the requested workspace and runs all selected
  program-wide checks over it, preserving cross-package relationships. In
  stats, `skippedLocal` marks packages omitted from package checks. This mode
  may report existing findings. Missing revisions, files outside the loaded
  graph, deleted files, changes to build constraints, non-Go changes (including
  module or configuration files), incomplete types and baseline freshness
  checks trigger a full scan with a warning. Use full scans for changes to
  the build environment or ignored inputs outside Git's view.
* **New findings**. `-new-from` compares full scans with the same current
  policy and binary. The base is materialized in a temporary directory with
  a private Git index. There is no branch switch or change to the user's
  index. A broken or degraded base analysis is an error. A new target absent
  from the base has no earlier findings. Comparisons use v4 fingerprints, so
  moving a declaration down a few lines does not create debt. Renaming a file
  may change its identity. Expired baseline entries stay visible. Base analysis
  may require additional dependency downloads. External local replacements
  must also be resolvable in the snapshot.

Neither mode writes an acceptance baseline. To review debt directly, run
`solidlint baseline diff -details -baseline .solidlint-baseline.json ./...`.
Text includes locations and reasons. JSON includes full added findings, stale
entries with annotations and a live count. Without `-details` the existing
summary and fingerprint lists are preserved.

## Investigate a finding

```sh
solidlint check -details -fail=false ./...
solidlint explain <fingerprint> -profile=all ./...
solidlint watch -interval=2s -fail=false ./...
```

Copy the fingerprint from a JSON report or expanded text. Reuse the original
targets and policy. `explain` reruns the scan and shows the matching source
line, metric thresholds, related locations, remediation and a legitimate
exception to review. It can also return JSON. For supported type findings,
disconnected groups of methods derived from shared fields and calls are
possible extraction candidates. Verify domain responsibilities before making
a change. No source edits are applied.

`watch` runs immediately, then checks source and policy file modification
times and sizes every second by default. It includes module and workspace
inputs, explicit configuration and baseline files. It ignores `.git`, `.cache`
and `node_modules` directories. Each scan finishes before another starts.
Fixing a broken file triggers a new scan. Interrupt with Ctrl+C to return the
last scan's status. Use file outputs for the latest machine-readable report.

## Evaluate a policy

```sh
solidlint check -fail=false -format=json ./... >before.json
solidlint evaluate -previous=before.json \
  -compare-threshold=max_interface_methods=10 \
  -baseline=.solidlint-baseline.json -format=json ./...
```

All comparison flags are optional. The report counts findings by rule and
package before baseline filtering, matched suppressions by check and reason,
recurring accepted debt, expired entries, type completeness and per-check
coverage. `nearThreshold` counts findings with at least one triggering metric
within one unit of its boundary. These are candidates for review. A count
cannot establish a false positive.

`-previous` accepts a prior findings JSON array with schema v3 and fingerprint
v4. Use equivalent targets and policy when comparing releases. Repeat
`-compare-threshold` to trial several overrides in a second analysis. Each
comparison lists added and removed fingerprints and an unchanged count. No
threshold, baseline or suppression is changed automatically.

## Reusable GitHub Action

Use the action from a checkout containing this change. For another repository,
replace `./` with `ExtroNovosib/solidify@<commit>` pinned to a commit that
contains `action.yml`. A tag for the CLI alone may predate the action.

```yaml
permissions:
  contents: read
  security-events: write
jobs:
  solidlint:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with:
          go-version: '1.26.x'
      - uses: ./
        with:
          version: v0.6.0
          profile: stable
          target: ./...
          cache: 'true'
          upload-sarif: 'true'
          fail: 'true'
```

The action supports Linux and macOS, amd64 and arm64. It downloads the pinned
archive and release checksums over HTTPS and verifies SHA-256 before extraction.
The input `baseline` is optional. Omit `profile` to respect project policy.
The default is text enforcement with caching on and SARIF upload off.
Enable upload only where code scanning and the required permission are
available. With upload enabled the action submits SARIF before propagating
the finding exit status.

Run `bash scripts/action_test.sh` to check release selection, checksum handling,
SARIF and exit codes offline with a locally built archive.
