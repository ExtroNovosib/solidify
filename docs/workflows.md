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

For an existing Go module, run `solidlint init --guided` in the directory with
`go.mod` or specify `-dir`. Review the profile, package count and findings,
then choose integrations. Press Enter for GitHub and pre-commit, or enter
`none` for configuration only. You can also preselect a single CLI integration
with `-target`. Existing configurations, workflows and baselines are preserved.

Only type `accept` if you have reviewed every displayed finding. Supply a
specific reason of at least 12 characters. Incomplete scans never offer
blanket acceptance. Setup lists new files and requires confirmation before
writing. Decline the last prompt to leave the directory unchanged. If you
accepted debt or already had a baseline, the new integrations pass
`-baseline=.solidlint-baseline.json`. Add this option to your own local checks
too. Existing jobs and hooks need the option added separately. Run
`pre-commit install` to activate a generated hook.

Without `--guided`, `init` writes the same stable configuration as `config init`.
Use `-dir` to choose a project. Generation is non-interactive. Existing destinations stop the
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

Release builds from v0.7.0 onward pin their own tag in generated integrations.
Development builds cannot assume an unpublished tag exists. They use v0.6.0
in standalone templates. The GitHub compatibility workflow compares against
a temporary reviewed base on PRs, or uses your explicit baseline if supplied.
Forks get text diagnostics. Use the source action below for native Git
comparisons and annotations. The GolangCI target only creates plugin files.
Its settings are independent of CLI configuration.

`doctor` resolves the policy and runs a diagnostic scan. It lists the Go and
optional GolangCI executables, the selected profile, checks available to the
module plugin, CLI-only checks, incomplete type information and configuration
warnings. Use `-format=json` for scripts. The stable profile has nine CLI
checks. Six work in the plugin. Type dispatch, layer imports and interface
contracts require the CLI. Unconfigured optional policies appear in coverage.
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

## Review with a coding agent

The [solidlint skill](../skills/solidlint/SKILL.md) covers planning, edits,
Git review and final verification, including a [v0.7 fallback](../skills/solidlint/references/review.md#v07-fallback).
The [general Go skill](../skill/SKILL.md) covers architectural decisions.
For this checkout, save the evidence outside the working tree.

```sh
reports=$(mktemp -d)
solidlint check -format=agent -new-from=HEAD -limit=5 -max-bytes=4096 \
  -agent-out="$reports/review.json" ./...
solidlint explain <prefix> -from-report="$reports/review.json" -format=json
```

Run the explanation with a reference from the first command. Check exit status
and stderr before opening a file. Exit 1 can leave a complete review. Exit 2
can leave a previous file in place. The saved report includes the full list
after suppressions, exclusions, baseline and Git filtering. `-agent-out` works
with any check or watch format, alongside JSON, SARIF and stats. Use distinct
destinations. Watch replaces the file on each successful scan, so preserve the
matching version if you plan to use a reference later.

| Display option | Behavior |
|---|---|
| `-format=agent` | Shows the requested mode, scope, coverage gaps and totals. Rows are ordered by severity, portable location, check ID and fingerprint. |
| `-agent-detail=index` | Shows reference, severity, location and check ID. Default with `-agent-out`. |
| `-agent-detail=message` | Adds the diagnostic message. Default without a saved report. |
| `-agent-detail=advice` | Adds the first related group and guidance when available. This restores the v0.8 row format. |
| `-limit=N` | Displays at most N complete findings, including zero. The default shows all. |
| `-summary` | Omits all rows. Use without `-limit`. |
| `-max-bytes=N` | Limits UTF-8 stdout including newlines. The default has no cap. A budget below the mandatory summary returns exit 2 with the minimum size. |

Display controls require the agent format. Grouping and expanded text use
other formats. `visible` counts all eligible findings before display limits,
`omitted` counts rows withheld from stdout, and `at-or-above` counts all
eligible findings at or above the failure threshold. `fail=false` keeps
these counts in a report-only run. `new-from` also shows how many current
findings survived the comparison and how many matched existing fingerprints.
It cannot establish how many issues were fixed. `full-fallback` means the
requested changed-package analysis ran over the full scope. Inspect warnings
and the per-check coverage in the report before drawing conclusions.

With a saved review, each reference is a unique prefix of at least eight
hex digits across the entire filtered report. Offline explanation accepts
8–64 digits and only the report and optional text/JSON format. It reads no
Go files, Git state or policy. It uses saved guidance, metrics, related
locations and any extraction candidates. Without a saved review, use the
full fingerprint and original scan options for a live explanation.

The [agent review schema](../schemas/solidlint-agent-v1.schema.json) is
versioned separately from findings. It includes coverage before baseline and
Git filtering, stage totals, package-to-module ownership, the build and
policy digests and the filtered findings. In multi-module workspaces the
agent view qualifies locations with the owning module path. Fingerprints
still match the canonical JSON from the same scan. Keep the same target
order across runs because v4 uses the analysis root for identity. The report supports
explanation only. It cannot replace a baseline or prove behavioral correctness.
It omits raw source lines but messages, paths and diagnostics can contain
project information. Keep these files private and review them before sharing.

## Verify a refactor

On builds that list `plan-change` and `review` in help, start with the
[semantic queries](queries.md). Capture an [extended snapshot and run a
consolidated review](change-review.md) to compare both starting points and
the current gate in one command. See the [MCP guide](mcp.md) for private
session snapshots and bounded requests, and [local measurements](evaluations/agent-v1.4.md)
for the cost of paging and incremental edits. The individual operations below
remain available.

Start at a module root. The following example uses the Repository fixture
in a private copy. Substitute your own target and symbol when using it in a
project. Run each command separately and keep the exit code and stderr.

```sh
reports=$(mktemp -d)
solidlint context -interface=Repository ./...
solidlint policy -format=agent ./...
solidlint snapshot -out="$reports/before.json" ./...
# Edit files, then compare both the starting tree and the Git commit.
solidlint verify -before="$reports/before.json" -format=json ./...
solidlint impact -from=HEAD ./...
go test ./...
solidlint check ./...
```

**Look up a boundary.** Use `context ./internal/orders` for one subtree.
To find callers outside that directory, scan `./...` and select one of
`-package`, `-symbol`, `-interface` or `-constructor`. If a name is ambiguous,
select a qualified name from the candidates. Use `-format=json` for
declarations, method sets, observed uses, construction sites, clusters,
related risks, configured policy and coverage. Package names refer to Go
import paths. External callers and runtime reachability remain unknown.
[Architecture policy](architecture.md) explains what is configured and
which owners could be verified.

**Inspect a finding.** An agent report can group related fingerprints across
locations. A finding can belong to several groups. For example, a consumer
may use only `Save` while a read-only implementation stubs both `Save` and
`Delete`. A smaller interface still accepts that implementation. The saved
explanation includes signatures, sites, constraints, exceptions and proposed
tests. Validate the actual writer and the value passed to it before changing
a public API. The index is rebuilt on cache hits and only requested by
these workflows, inline advice or a saved agent review.

**Compare the same inputs.** `snapshot` records a full selection, including
uncommitted sources, coverage, active policy, build identity, source digests,
suppression reasons and baseline dispositions. Successful capture returns
0 even with findings. Invalid flags, analysis errors and write failures
return 2. Use a private destination and preserve the original. Ordinary
reviews, display filters, partial Git modes and baseline-writing options
cannot be used for capture. Source digests cover loaded Go files and module
manifests. Omitted Go files in those package directories are marked separately so adding a build tag cannot masquerade as deleting a file. The snapshot does not capture arbitrary runtime data.

Use the same executable, Go environment, target order, build tags, test
selection, policy and baseline for `verify`. Add `-focus=<fingerprint>`
using a full key or unique prefix from the snapshot to require resolution
of one specific finding. New blocking findings anywhere in the selected
scope still count. The comparison reports changes, unchanged count,
remaining related groups, coverage, reasons and observed API and dependency
changes. Signature and method summaries are advisory and cannot establish
source or binary compatibility.

| Verdict | Exit | Interpretation |
|---|---|---|
| `PASS` | 0 | Comparable scan with no blocking addition or unresolved targeted risk. Earlier unrelated findings can remain. |
| `REVIEW_REQUIRED` | 1 | Inspect related risks, hidden findings, possible moves, configuration changes or incomplete coverage. |
| `REGRESSION` | 1 | A new finding reaches the failure threshold. Check any accompanying review reasons too. |
| Input or execution error | 2 | Correct the failure before using a result. |

`impact` applies today's policy to both the Git revision and the current
files, including untracked Go files. It bypasses the fingerprint-only base
cache and uses the same verdicts as `verify`. It can find an added caller
passing a concrete stub to a consumer when `-new-from` correctly reports
zero new fingerprints. The [dependency flow guide](dependency-flow.md)
shows how the analyzer follows receiver fields, constructors and invoked
callbacks to a selected implementation. Review possible and unresolved
paths with the coverage limits. Traversal stops at eight nested calls or
100,000 visits. The separate implementation search stops at 250,000
candidate pairs. Static comparisons always leave behavior untested.

### Compare alternatives before editing

Prepare independent unified diffs against the exact captured working tree.
Use a trusted checkout and Go toolchain. Resolve dependencies before simulation.

```sh
solidlint simulate -before="$reports/before.json" \
  -candidate=split.patch -candidate=inject.patch -format=json ./...
```

Each candidate starts in a separate private copy with local edits. Supply
newline-terminated unified diffs up to 16 MiB. Regular Go sources can be
created, changed, deleted or renamed. Use Git rename metadata, including
the similarity index and both rename paths. Renames with edits also need
matching diff headers and hunks. An existing `go.mod` or `go.sum` can be
edited. Manifest changes require review even when the candidate builds.

For a single module, use patch paths relative to its root. With an active
`go.work`, use paths relative to the workspace file's directory. Select
modules explicitly in both commands, for example `./app/... ./lib/...`.
The private copy includes the declared modules and local replacements,
including sibling modules and absolute local paths. A snapshot binds the
workspace files and those modules' Go sources and manifests. Regenerate
old snapshots before comparing. New replacement destinations must already
belong to the copied module set.

Simulation rejects symlinks, permission changes, external package drivers
and missing local replacements. It disables module downloads in the copy
and uses the original Go version. It never runs project tests, hooks,
generated commands or scripts. A stale snapshot stops the comparison.
A patch touching a source outside the selected packages or a disabled test file requires review, even if the rest of the patch passes. Inspect every candidate's error or verdict. Exit 2 takes precedence for
errors, then 1 for review or regression, then 0 if all pass. Run separate
behavior tests on the chosen implementation.

### Upgrade an agent integration

Check `solidlint help` for commands and `solidlint check -h` for flags.
Use the [older workflow](../skills/solidlint/references/review.md#v07-fallback)
on v0.7. Existing v0.8 review files without groups still support offline
lookup. Upgrade strict readers to the [bundled schemas](../schemas/README.md)
before consuming new reports. Recreate snapshots after changing builds.
JSON v3, fingerprint v4, SARIF and baseline v5 remain compatible. The
stable profile now enforces [configured architecture policies](architecture.md#upgrading-from-v080).
For long-running clients use [MCP over stdio](mcp.md). See the
[workflow evaluation](evaluations/agent-v1.md) for measured tradeoffs.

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

`-new-from` caches only fingerprint sets from successful, complete base scans.
The key includes the resolved commit, repository, targets, Go environment,
effective policy and exact executable. Repeated comparisons still analyze the
working tree and honor expired baseline entries. A base with mutable inputs
such as local replacements or a Go workspace bypasses this cache. Set
`-cache-debug` to see hits, or `-cache=false` to bypass reuse.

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
threshold, baseline or suppression is changed automatically. Threshold
comparisons also identify each affected symbol and location. Run
`solidlint tune ./...` for a read-only preview using observed measurements.
See [threshold tuning](tuning.md) for the sampling criteria and limitations.
Watch and [the editor server](editor.md) reuse package data as documented
in [incremental analysis](incremental.md).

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
        with:
          fetch-depth: 0
          persist-credentials: false
      - uses: actions/setup-go@v7
        with:
          go-version: '1.26.x'
      - uses: ./
        with:
          version: source
          mode: auto
          annotations: 'true'
          target: ./...
          cache: 'true'
          upload-sarif: 'true'
          fail: 'true'
```

By default the action builds the CLI from its own pinned checkout with
`GOWORK=off`. The caller's project is analyzed with its usual Go workspace.
For Linux or macOS on amd64 or arm64, you can pass an explicit release
`version` to download the archive and verify SHA-256 against its release
checksums. Older v0.6.0 binaries require `mode: full` on PRs and print text.

Both `mode: auto` and `mode: new` compare pull requests to the event's base
SHA and run full checks on pushes. Pass `new-from` to select an explicit
revision, or `mode: full` to always scan all findings. Missing revisions are
errors. Fetch the base in the checkout step. Omit `profile` to respect the
project's configuration. Use the optional `baseline` input for accepted debt.

By default, annotations and caching are enabled and SARIF upload is disabled.
Enable uploads only for repositories with code scanning and the required
permissions. The action produces inline annotations and a SARIF file from
one current scan. It publishes the file before returning the finding exit
status. On pull requests from forks, annotations stay visible and uploads
are skipped even when requested.

Run `bash scripts/action_test.sh` for offline tests of release checksums,
source builds, change comparisons, forks, full scans and finding exit status.
