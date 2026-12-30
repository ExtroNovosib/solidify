# solidlint

`solidlint` finds explainable SOLID design smells in Go code. It complements
`golangci-lint`; it does not prove that a program is SOLID.

solidlint requires Go 1.26. In this checkout the default `stable` profile selects nine
corpus-backed checks. Seven work without an architecture policy, including
`SOLID-S/large-type`, `SOLID-S/data-clump`,
`SOLID-O/type-dispatch`, the three stable `SOLID-I/*` checks, and
`SOLID-D/concrete-dependency`. The CLI also enforces `SOLID-D/layer-import`
and `SOLID-D/interface-contract` when you configure their
[architecture policies](docs/architecture.md). With the v0.8.0
binary, explicitly enable those two checks. Use `-profile=all` for all 34 checks or
`-enable-checks=SOLID-S/complex-function,...` for granular experimental opt-in.
Use `-profile=calibration` for the dedicated high-precision ISP lane
(`SOLID-I/consumer-role` and `SOLID-I/unused-dependency`); see
[the calibration profile](docs/profiles/calibration.md) for the reviewed
reference backend configuration.

The tool uses `golang.org/x/tools/go/packages` to load a consistent module
universe and `go/types` facts for cross-package checks. Its default `auto`
analysis mode collects type information when possible and falls back to
syntax-only heuristics when a package cannot be fully resolved.

`-analysis=syntax` never type-checks and runs only checks declared equivalent or
conservative in the registry. `-analysis=types` requires complete types for the
requested universe and exits 2 when resolution fails. `-analysis=auto` warns
once per incomplete package and runs only that package's syntax-capable checks.
A types-required check never emits from an incomplete package. Type information is used for SRP
metrics, interface contracts, embedded interfaces, concrete dependencies, and
module-wide OCP correlation; all checks remain explicitly heuristic.

See the [v1 compatibility contract](docs/compatibility.md) for supported
interfaces, migration from v0.8.0 and the release checks.

## Installation

`solidlint` requires Go 1.26 when installed from source. Pin a release in local
and CI automation so upgrades remain deliberate:

```sh
go install github.com/ExtroNovosib/solidify/cmd/solidlint@v1.4.0
solidlint -version
solidlint -fail=false ./...
```

Prebuilt Linux, macOS, and Windows archives for amd64 and arm64 are available
from [GitHub Releases](https://github.com/ExtroNovosib/solidify/releases). Each
release includes SHA-256 checksums and archive SBOMs. Prebuilt binaries install
without a Go toolchain, but solidlint loads packages through the `go` command,
so Go must be on `PATH` when it runs.

For GitHub Actions, keep installation and enforcement explicit:

```yaml
- uses: actions/setup-go@v7
  with:
    go-version: "1.26.x"
- run: go install github.com/ExtroNovosib/solidify/cmd/solidlint@v1.4.0
- run: solidlint ./...
```

Use the standalone CLI when you need all checks, module-wide correlations,
architecture policy, baselines, JSON, or SARIF. The GolangCI-Lint module plugin
described below intentionally exposes only package-scoped analyzers.

## Usage

```sh
go build -o solidlint ./cmd/solidlint
./solidlint check ./...
./solidlint ./... # legacy form; equivalent to "check"
./solidlint check -profile=all -fail=false ./...
./solidlint check -profile=calibration -config testdata/calibration/reference-backend.yml -fail=false /path/to/backend/internal
./solidlint -enable-checks=SOLID-S/complex-function ./...
./solidlint ./internal/analyzer/
./solidlint --help
./solidlint checks list
./solidlint checks explain SOLID-I/fat-interface
./solidlint config init > .solidlint.yml
./solidlint config validate
./solidlint stats -format=json ./...
./solidlint -analysis=syntax -rules=S,I ./internal/...
./solidlint -tests -fail-level=error ./...
./solidlint -threshold max_interface_methods=6 -threshold min_tcc_percent=40 ./...
./solidlint -quiet ./...
./solidlint -format=json ./... > findings.json
./solidlint -format=sarif ./... > findings.sarif
```

Supported rules are `S` (single responsibility), `O` (open/closed), `L`
(Liskov substitution), `I` (interface segregation), and `D` (dependency
inversion). Findings are heuristics: configure thresholds and review them in
the context of the codebase.

OCP checks include repeated/large type dispatch, repeated discriminator
branches, runtime-exhaustiveness defaults, concrete parameters used only
through methods, closed factories, configured implementation-package coupling,
and structurally parallel implementations. The existing
`SOLID-S/flag-argument` check covers flag arguments so they are not duplicated
under OCP.

DIP checks include zero-config concrete field/constructor dependencies plus
policy checks driven by the same `architecture:` lists as
OCP implementation coupling. `SOLID-D/layer-import` emits one finding per
forbidden import (threshold 1), while `SOLID-O/implementation-coupling`
aggregates implementation imports per package (default threshold 2). Additional
architecture-aware DIP checks flag hidden construction inside factories,
implementation wiring outside composition roots, infrastructure error leaks in
logic packages, and transport types in logic signatures.

| Check ID | What it flags |
|----------|---------------|
| `SOLID-D/concrete-dependency` | Struct field or `New*` constructor depends on a concrete `*Type` instead of an interface (works without architecture config) |
| `SOLID-D/layer-import` | A package imports a forbidden layer or dependency, including configured logic package restrictions |
| `SOLID-D/interface-contract` | An interface changes owner or adds a method outside the configured allowlist |
| `SOLID-D/hidden-construction` | `New*` / `Provide*` factory constructs an implementation type into a returned struct field instead of receiving it via a parameter |
| `SOLID-D/wiring-outside-root` | Implementation constructor called outside a configured composition root (suppressed when already reported as hidden construction) |
| `SOLID-D/infra-error-leak` | Logic package compares against infrastructure sentinels such as `sql.ErrNoRows` |
| `SOLID-D/transport-leak` | Logic function exposes transport types such as `*http.Request` or `*sql.Tx` in parameters or results |

All `SOLID-D/*` checks are disable-able via `disabled_checks` and
`//solidlint:ignore SOLID-D/<check-id> reason`.

LSP checks are deliberately narrow and require type information. They flag an
`io.Reader`-compatible `Read` method that reconstructs or wraps `io.EOF`
(callers may compare EOF with `==`) and an embedded interface that supplies
promoted methods but is never initialized anywhere in the analyzed workspace.
The latter is advisory because initialization outside the scanned workspace
cannot be proven absent. Unsupported/no-op interface methods remain ISP
findings, while type switches remain OCP findings.

Type-level SRP metrics aggregate receivers across every file in a package. A
`.go` target is therefore a package selector: `./solidlint internal/cli/run.go`
analyzes the complete `internal/cli` package. Directory targets retain their
recursive behavior, and relative patterns such as `./...` resolve from the
current directory, as they do for `go list`.

### Project setup and review

The [workflow guide](docs/workflows.md) covers the current checkout's
integration templates, [reusable GitHub Action](action.yml), Git comparisons,
watch mode, fingerprint explanations, and evaluation reports.

```sh
./solidlint init --guided
./solidlint init -target=github
./solidlint doctor ./...
./solidlint check ./... -json-out reports/findings.json -sarif-out reports/findings.sarif -stats-out reports/stats.json
./solidlint check -changed-from=HEAD ./...
./solidlint check -new-from=origin/main ./...
./solidlint watch -interval=2s ./...
./solidlint evaluate -compare-threshold=max_interface_methods=10 ./...
./solidlint tune ./...
./solidlint lsp
```

Choose one setup command. Guided setup previews findings, preserves existing
files, and asks before writing a reviewed baseline. The [GitHub
Action](docs/workflows.md#reusable-github-action) compares PRs with the base
commit and runs full checks on pushes. [Tune](docs/tuning.md) previews policy
changes without editing your configuration. [Editor support](docs/editor.md)
provides diagnostics on save, hover guidance, related locations and reviewed
suppression edits over stdio. Watch and the editor share the
[incremental loader](docs/incremental.md). These workflows are available in v0.7.0 and later.

`-changed-from` selects package checks for changed sources and their importers.
Program checks retain the full workspace. `-new-from` compares fingerprints
against a separate scan of the named revision. Use one Git mode at a time.
`init` protects existing files and also supports `gitlab`, `pre-commit`, `make`
and `golangci` targets.

### Coding agents

Use the [solidlint skill](skills/solidlint/SKILL.md) for CLI reviews and the
[Go SOLID skill](skill/SKILL.md) for design guidance. To install either,
copy its directory, including any references, into your agent's skill directory.
Check `solidlint check -h` for `-agent-out` if you use a pinned binary.

```sh
solidlint check -format=agent -agent-out=review.json -limit=5 -max-bytes=4096 ./...
solidlint explain <prefix> -from-report=review.json
```

Replace `<prefix>` with a displayed reference. The second command reads only
the [saved review](docs/workflows.md#review-with-a-coding-agent). Display
limits leave the full filtered report and the check's failure threshold intact.
With a saved report the preview lists references, locations, severity and
rule IDs. Add `-agent-detail=message` for the diagnostic text or
`-agent-detail=advice` for inline refactoring guidance.

For a refactor, capture the working tree before changing it. Compare against
that snapshot and check the Git diff for new callers of existing risks.

```sh
reports=$(mktemp -d)
solidlint snapshot -out="$reports/before.json" ./...
# Edit the implementation and its tests.
solidlint verify -before="$reports/before.json" ./...
solidlint impact -from=HEAD ./...
go test ./...
```

For builds listing `plan-change` and `review` in `solidlint help`, use
[semantic queries](docs/queries.md) to plan an edit and
[consolidated review](docs/change-review.md) to compare both starting
points and run the full selected lint check together.

```sh
reports=$(mktemp -d)
solidlint snapshot -extended -out="$reports/start.json" ./...
solidlint plan-change -symbol=Repository -operation=split_interface -format=agent ./...
# Make the change and run the relevant behavior tests.
solidlint affected-tests -from=HEAD ./...
solidlint review -before="$reports/start.json" -from=HEAD -format=agent ./...
```

Replace `Repository` with the target declaration. Inspect the reported
[dependency paths](docs/dependency-flow.md) even when no fingerprint is new.
The [MCP server](docs/mcp.md) provides 18 read-only tools including private
review sessions, bounded queries and isolated candidate comparisons.
The [workflow guide](docs/workflows.md#verify-a-refactor) covers individual
checks, saved snapshots, grouped evidence and simulation.
The [evaluation](docs/evaluations/agent-v1.md) covers the cases where warning
counts alone missed unsafe behavior. The [follow-up evaluation](docs/evaluations/agent-followup.md)
covers token counts, paired reviews, architecture checks and timing limits.

## Output

Choose `-format=text`, `json`, `sarif`, `github`, `markdown` or `agent`. Use
`-group-by=package` with text or Markdown and `-details` for expanded text.
`solidlint explain <fingerprint>` shows the evidence for one finding. You
can write JSON, SARIF and stats files from the same scan. A finding
causes exit status 1 by default; pass `-fail=false` for report-only jobs.
`-fail-level=note|warning|error` selects the minimum severity that fails
(the default is `warning`). Pass `-tests` to include `_test.go` files, and use
`-version` to print the build version. `-threshold key=value` sets any
threshold from the configuration file's `thresholds` section and may be
repeated; it overrides the configuration file, and naming the same key through
a dedicated flag as well is a usage error (exit 2). The dedicated flags
`-max-methods`, `-max-func-lines`, `-max-params`, `-max-switch-cases`,
`-max-interface-methods`, `-isp-min-methods`, and `-isp-usage-ratio-percent`
remain available. Defaults are `max-params=8` and `max-interface-methods=8` so
cohesive Go workflow helpers and moderately sized ports stay quiet.
When a configuration file is discovered from the scan targets, solidlint prints
`solidlint: using config <path> (discovered from scan target); profile=<profile> checks=<n>`
to stderr; `-quiet` suppresses that informational line but never warnings or
errors. For discovery on large
packages, prefer `-rules S,I` and `-fail=false`; use baselines before turning
`-fail` on mega-packages.

### Canonical validation gate

Local development has explicit short, full, and release tiers:

```sh
make check-fast
make check
SOLIDLINT_VERSION=v1.4.0 make check-release
```

`make check-fast` runs formatting, `go vet`, unit tests, integration tests, and
self-lint for the edit loop. `make check` adds subprocess E2E, race, coverage,
smoke, precision, cache parity, SARIF/schema, module/shared plugin, version,
publisher and vulnerability gates, with each target owned once. The publisher
test uses a disposable local Git remote. Use `make check` before pushing.
If you use toolchain shims, compare `go version` with the Go version in
`govulncheck -version`. Set `GOTOOLCHAIN` to the same patched Go release for
both commands when they differ.
`make check-release` additionally builds and verifies the local release
snapshot and tests the specified module version in a clean external consumer.
The installed version can differ from the checkout. The command above tests
the published pin. For release qualification use the intended public commit
or tag. `make release-snapshot` needs GoReleaser, Syft, Python 3 and the
v0.8.0 Git tag. It rebuilds `dist/`, verifies the six archives and their
SPDX inventories, then runs the [upgrade replay](docs/compatibility.md#release-evidence)
against the native archive. Use `make verify-release` to repeat validation on
the freshly built files.

To prepare and publish a release end to end, set `NEXT_VERSION` to the next
unused `vMAJOR.MINOR.PATCH` tag. The script defaults to `main`. This repository
uses `master`, so specify it explicitly.

```sh
RELEASE_BRANCH=master make publish VERSION="$NEXT_VERSION" PUBLISH_FLAGS=--dry-run
RELEASE_BRANCH=master make publish VERSION="$NEXT_VERSION"
```

The script verifies the branch and remote history, updates README release pins,
moves the `## Unreleased` entries of `CHANGELOG.md` under a new `## VERSION`
heading (it refuses to publish without release notes), shows the complete
change set, and asks once before proceeding. It runs the full
local gate and a GoReleaser snapshot, stages and commits the qualified changes,
pushes the configured release branch, validates that exact public commit from a clean external consumer,
then creates and pushes the annotated tag. The tag starts the GitHub Release
workflow. Untracked files outside `.plans/` are included unless ignored.
Staged plan edits block publication. If the branch or release inputs change
during qualification, the script stops before publishing them. On cancellation
or a failed check it restores untouched release notes and README pins. Use
`PUBLISH_FLAGS="--yes --skip-checks"` only when automating a release whose local
and external-consumer qualification already passed for the exact content.
When GoReleaser is not installed globally and `GORELEASER` is not set, the
publisher installs the pinned open-source GoReleaser v2.17.1 executable into the
ignored `.cache/release-tools` directory automatically.

Keep report-only scans separate from enforcement. In this repository,
`make report` and `make enforce` scan `./internal/analyzer/...` so the tool
lints its own analyzer implementation. Fixture corpora under `testdata/` are
not part of that self-check; `make enforce` also reads `.solidlint-enforce.yml`
and fails on findings not listed in the checked-in `.solidlint-baseline.json`.
`make precision` verifies the fixture contract: the positive corpus produces
the expected findings and the clean corpus produces none.
`make lint` runs both `golangci-lint` and `make enforce`.

JSON is strict schema version 3. Each result has `fingerprintVersion: 4`, a
stable rule `id`, `maturity`, `subject`, `identity`, `severity`, `evidence`,
source location, and a portable fingerprint that survives
checkout-path and line-only changes. When two findings of one check in one file
would share an identity, such as reports on same-named methods of different
receivers, only those identities gain a `receiver=` qualifier, or a
source-order `occurrence=` qualifier when no receiver tells them apart.
Repository paths in JSON and SARIF are
relative to the containing module root; external files are kept unambiguous.
Text output prints paths relative to the working directory for files under it
and leaves other paths absolute; JSON and SARIF always use portable
module-relative paths, independent of the working directory. External findings preserve an
unambiguous URI or path and may not map to repository annotations in code
review UIs.
The output schema is checked in at `schemas/solidlint-result-v3.schema.json`.
SARIF output is SARIF 2.1.0 and includes rule metadata, locations, GitHub's
`primaryLocationLineHash`, and standards-compliant suggested fixes.

### Configuration, suppressions, and baselines

`solidlint` discovers `.solidlint.yml` (preferred) or `.solidify.yml` upwards
from each scanned target, or uses `-config path`. Both names are fully
supported; one directory holding both is a configuration error (exit 2).
`solidlint config validate` without a path checks `.solidlint.yml` in the
current directory, or `.solidify.yml` when only that exists. Suppression
directives likewise accept the `solidlint:` prefix alongside the original
`solidify:` prefix (see below). Targets that resolve to different configuration scopes must be
scanned separately or with an explicit `-config`; policy never silently depends
on the shell's current directory. CLI thresholds, rules, and `fail-level` take
precedence.
`allow_dependencies` applies to concrete dependencies reported by both DIP and
OCP checks.

```yaml
enabled_rules: [S, I, D]
exclude: [vendor/**, generated/**]
disabled_checks: [SOLID-S/data-clump]
allow_dependencies: [log.Logger]
fail_level: error
thresholds:
  max_methods: 8
  min_large_type_signals: 4
  min_import_cluster_methods: 3
  isp_min_methods: 3
  isp_usage_ratio_percent: 50
  ocp_min_dispatch_sites: 2
  ocp_min_shared_variants: 2
  ocp_dispatch_overlap_percent: 60
  ocp_min_concrete_parameter_methods: 2
  ocp_min_implementation_imports: 2
  ocp_min_parallel_functions: 3
  ocp_min_parallel_nodes: 20
  ocp_parallel_similarity_percent: 90
severity:
  SOLID-I/fat-interface: error
  SOLID-I/usage-ratio: warning
  SOLID-I/stub-implementation: warning
srp:
  orchestrator_suffixes: [Handler]
ocp:
  discriminator_fields: [Kind, Type, Status, Mode, Variant]
  allow_dispatch_types: []
  allow_packages: [github.com/ExtroNovosib/solidify/internal/parser/**]
isp:
  wiring_aggregate_suffixes: [Bundle, Deps, Dependencies, Stores]
  consumer_packages: [github.com/ExtroNovosib/solidify/internal/usecase/**]
architecture:
  logic_packages: [github.com/ExtroNovosib/solidify/internal/service/**, github.com/ExtroNovosib/solidify/internal/usecase/**]
  implementation_packages: [github.com/ExtroNovosib/solidify/internal/providers/**, github.com/ExtroNovosib/solidify/internal/adapters/**]
  composition_roots: [github.com/ExtroNovosib/solidify/cmd/**, github.com/ExtroNovosib/solidify/internal/app/**]
dip:
  infra_error_packages: [database/sql]
  transport_types: [net/http.Request, net/http.ResponseWriter, database/sql.Tx]
  domain_packages: [github.com/ExtroNovosib/solidify/internal/domain/**]
  data_bag_suffixes: [Config]
  detail_imports: [database/sql, database/sql/driver, net/http, os/exec]
```

The naming-convention lists `srp.orchestrator_suffixes`,
`isp.wiring_aggregate_suffixes`, `dip.domain_packages`,
`dip.data_bag_suffixes`, and `dip.detail_imports` replace built-in defaults
only when set; the example shows those defaults. When `dip.domain_packages` is
empty, a package named `domain` (or whose import path ends in `/domain`) holds
passive domain data.

Suppress one finding with a specific ID and explanation, on the finding line,
the preceding line, or elsewhere in the owning declaration header:
`//solidlint:ignore SOLID-I/fat-interface legacy RPC API`. The ID is a concrete
check ID or a rule family such as `SOLID-I`; a family matches every check of
that rule. A directive in a multi-line function signature covers all matching
parameter findings in that signature, but not findings from the function body.
`//solidlint:ignore-file SOLID-S/large-type reason` anywhere in a file covers
every matching finding whose primary position is in that file; it never
suppresses a finding in another file through a related location. The original
`//solidify:ignore` and `//solidify:ignore-file` spellings remain fully
supported. Every directive needs a known ID and a non-empty reason; anything
else is a configuration error (exit 2). Prefer the narrowest form: family and
file-level directives hide more findings, including ones added later.

Exclude patterns use documented globs. `**` matches across path segments;
`generated/**` excludes any `generated` directory prefix. Malformed patterns
such as unclosed `[` are rejected at configuration load by
`ValidateExcludePatterns` instead of being treated as silent non-matches.
Excluded files are removed before metrics and related-location construction, so
they do not affect SRP aggregates or related locations on included findings.
Their declarations are also removed from type information by re-type-checking
the affected packages and their importers. When the remaining files cannot be
type-checked without them, solidlint keeps the loaded type information and
prints a warning rather than disabling type-based checks. Generated files (with
a standard `// Code generated ... DO NOT EDIT.` header) are never reported and
do not count toward SRP metrics, but their declarations stay part of type
information because handwritten code routinely uses them.

Accepted DIP debt and other intentional findings can be baselined with review
metadata:

```sh
solidlint baseline init \
  -baseline .solidlint-baseline.json \
  -baseline-reason "Reviewed migration debt" \
  -baseline-owner platform-team \
  -baseline-expires 2026-12-31 \
  ./...
git add .solidlint-baseline.json
solidlint -baseline .solidlint-baseline.json ./...
solidlint baseline diff -baseline .solidlint-baseline.json ./...
solidlint baseline update -baseline .solidlint-baseline.json \
  -baseline-reason "Reviewed new migration debt" ./...
solidlint baseline prune -baseline .solidlint-baseline.json ./...
```

Baseline document v5 stores each fingerprint together with its check ID,
portable path, subject, required reason, optional owner, and optional expiry.
The reader accepts v4 documents; an explicit `baseline update` migrates them to
v5 and requires a reason for newly accepted findings. Update preserves live
annotations and does not remove stale entries unless `-prune` is supplied;
`baseline prune` is the explicit stale-debt cleanup workflow. The deprecated
`-write-baseline` compatibility flag remains available but now also requires
`-baseline-reason`. `-baseline` filters accepted findings as before, except an
entry expires at the start of the UTC day after its `expires` date and then
remains live. The default `-baseline-expired=warn` reports that condition;
`-baseline-expired=error` fails the command. Use
`-baseline-stale=error` when stale entries should fail a check, or
`-baseline-stale=ignore` to suppress the notice.

The default package and program-group cache is stored in the platform user
cache, namespaced by the analysis root. Use `-cache-dir` to relocate it or
`-cache=false` to disable it. `-cache-debug` prints cache diagnostics to stderr.
Entries are keyed by the exact solidlint build, so development builds never
reuse each other's results; the build digest is remembered in the cache
directory and recomputed only when the executable's path, size, or modification
time changes. The key covers every policy setting that can change findings
(profile, checks, thresholds, analysis mode, exclusions, and every `srp`,
`ocp`, `isp`, `architecture`, and `dip` list) but not the cache location,
diagnostics, or version label. Each package entry also covers its own sources
and, per import: the exported API of packages loaded in the same run or in the
same module; the active Go release for standard-library packages; and the
importing module's `go.mod` and `go.sum` for other modules. When `go.mod`
replaces a module with a local directory, a `go.work` file governs the load, or
the module vendors its dependencies, those imports fall back to the exported-API
digest because their source can change without a version change.
`-cache-debug` reports API digest computations as `api_digests` and extra
source reads by the cache as `source_reads`. Workers share package and API
digests. Cached CLI scans reuse digests of the source bytes parsed by the
loader. `-timings` prints stage durations to stderr without changing JSON.
Syntax analysis does not request type, dependency, or export-file metadata.
For typed analysis, only packages that lose excluded files, plus their
importers, are re-type-checked; every other package reuses the loader snapshot
unchanged.
`solidlint --help` lists the available commands and common invocations.
`solidlint checks explain <id>` reports the check's documentation link,
configuration keys, remediation guidance, a compact before/after example
specific to that check, and the kind of legitimate exception that warrants review rather than a blind
source edit. `solidlint stats -format=json` returns structural execution
evidence—selected, executed, skipped, cache-hit, cache-miss runner groups,
per-package type completeness, and one reasoned coverage status for every
registered check—without requiring timing-log parsing. `-print-config` prints
resolved machine-readable policy without loading or analyzing packages;
`config schema` emits the strict config schema.

Use `solidlint policy -format=agent ./...` to inspect [architecture policy](docs/architecture.md), including named layers, interface ownership and allowed methods.

Architecture package lists are optional. Composition roots are
excluded from implementation-coupling and DIP layer/wiring/leak findings
because wiring concrete implementations is their responsibility.
`SOLID-D/layer-import` needs either named layers or both `logic_packages`
and `implementation_packages`. `SOLID-D/interface-contract` needs `contracts`.
When upgrading from v0.8.0, review existing policy files for newly enforced
boundaries. Use `disabled_checks` to defer a specific rule.

Run `make precision` to execute the reproducible positive/negative corpus
gate before enabling a rule by default.

### Troubleshooting

- **Stale baseline notices:** inspect with `baseline diff`, remove with the
  explicit `baseline prune` command, or use `-baseline-stale=ignore` /
  `-baseline-stale=error` as needed.
- **Configuration errors:** strict YAML rejects unknown fields, thresholds,
  disabled checks, and severity targets before analysis starts.
- **Cache surprises:** disable with `-cache=false` or relocate with
  `-cache-dir`; use `-cache-debug` for hit/miss diagnostics.
- **Plugin load failures:** build with `make plugin` and point golangci-lint at
  `./bin/solidlint.so`; plugins require a compatible Go toolchain and are
  primarily supported on Linux.
- **SARIF annotation gaps:** ensure repository artifacts use relative URIs with
  the bundled `ROOT` uriBase mapping; external files may not annotate in GitHub.

### Package directory scans

Type-level SRP metrics (`large-type`, `god-type`, cohesion,
`mixed-import-clusters`) aggregate every `.go` file in the same directory and
package name. A single `.go` argument selects and analyzes its containing
package, so receiver methods in sibling files remain part of the result.

DIP field and constructor findings are suppressed in packages matching
`architecture.composition_roots`. Field findings are also suppressed on
zero-config composition roots that wire at least five concrete collaborators
(`dip_composition_root_fields`, default 5) and on thin bridge adapters with at
most two concrete struct dependencies and three relevant fields. Same-package
concrete types, `*Config` data bags (`dip.data_bag_suffixes`), and behaviorless
structs from domain packages (`dip.domain_packages`) are ignored; cross-package concrete behavior dependencies still flag.
In test fakes, domain entities and serialized DTOs kept only as returned or
asserted state are likewise ignored unless their methods are invoked or they
are passed into a constructor as collaborators.
Vendor or intentional concrete types can be allowlisted with
`dip.allow_dependencies` or baselined. Standard-library concrete types (for example
`*net.UDPConn`) are ignored when type information is available. `large-type`
skips passive DTOs (no methods), DTOs with a few accessors, thin wrappers with
one or two fields, cohesive types whose TCC meets `min_tcc_percent`, and
homogeneous multi-bucket managers whose methods share the same structural
shape. By default it also requires four independent size signals
(`min_large_type_signals`), except for extreme surfaces with more than twice
the method limit and more than the field limit. Serialized data carriers
(mostly `json`, `yaml`, `toml`, `xml`, or `mapstructure` fields with no
behavior or mostly accessors) are excluded from low-cohesion and field-level
DIP findings. Types whose names end in `Handler` (configurable with
`srp.orchestrator_suffixes`) are also excluded from `low-cohesion-type` because
command and HTTP handlers are usually intentional orchestrators. `http.ResponseWriter` and `context.Context` are excluded from
`usage-ratio` because callers typically touch only a small part of the stdlib
surface. `usage-ratio` examines exported function/method parameters and
interface-typed fields on exported consumers, aggregating field use across
receiver methods. Unexported helpers' parameter types are implementation
details. It analyzes module-owned interfaces, not interfaces from dependencies
such as database drivers; introduce a local port when that dependency needs ISP
review. Set `isp.consumer_packages` to scope `usage-ratio`, `consumer-role`, and
`unused-dependency` independently of architecture checks. It accepts the same
Go import-path patterns as `architecture.logic_packages`, including recursive
`/**` suffixes. When the ISP list is omitted or empty, these checks inherit
`architecture.logic_packages`. If both lists are empty, there is no package
include filter. Packages matching `architecture.composition_roots` are always
skipped by these three checks. A concrete field
deliberately returned through its owning type's API is also treated as an
explicit concrete contract rather than a field-level DIP violation.

## GolangCI-Lint plugins

The recommended integration is the GolangCI-Lint v2.12.2 module plugin. It is
compiled into a custom GolangCI-Lint binary; installing `solidlint` does not add
it to the stock `golangci-lint` executable.

Add `.custom-gcl.yml` to the consuming repository:

```yaml
version: v2.12.2
name: golangci-lint-solidlint
destination: ./.bin
plugins:
  - module: github.com/ExtroNovosib/solidify
    import: github.com/ExtroNovosib/solidify/plugin/solidlint
    version: v1.4.0
```

Enable the module plugin in `.golangci.yml`:

```yaml
version: "2"
linters:
  default: none
  enable:
    - solidlint
  settings:
    custom:
      solidlint:
        type: module
        description: explainable package-scoped SOLID checks
        settings:
          profile: stable
```

Build and run the pinned custom executable:

```sh
go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.12.2 custom -v
./.bin/golangci-lint-solidlint run ./...
```

The adapter is registered as `solidlint` from `plugin/solidlint`. Commit both
configuration files, but normally ignore the generated `.bin` directory.

The compatibility shared-object entry point is `cmd/solidlint-golangci`. Build
it with exactly the same Go 1.26.x toolchain, CGO setting, and overlapping
dependency graph as the host. Releases never distribute host-specific `.so`
files.

Build the compatibility plugin from a Solidify checkout with the same Go
toolchain used to install the stock host. The Make target uses the pinned
host's module versions and checksums for the shared object in a temporary
directory. The CLI and module plugin keep the repository dependency graph.

```sh
make plugin
# On Linux, build the host and verify that it reports the violation fixture.
make plugin-go-e2e
```

The module and shared-plugin tests run their fixture linters with private
temporary directories and lint caches. Each expects exit 1 and the
`SOLID-I/fat-interface` diagnostic. A host startup or locking error fails
the test.

Compatibility plugin settings use GolangCI-Lint v2 syntax:

```yaml
version: "2"
linters:
  default: none
  enable:
    - solidlint
  settings:
    custom:
      solidlint:
        type: goplugin
        path: ./bin/solidlint.so
        description: host-built solidlint compatibility plugin
        settings:
          profile: stable
```

Run `solidlint doctor -profile=all` to inspect plugin coverage from the
current registry. Six of nine stable checks run in the plugins.
`SOLID-O/type-dispatch`, `SOLID-D/layer-import` and `SOLID-D/interface-contract`
require the standalone CLI. Every OCP check,
`SOLID-L/nil-embedded-interface`, and all DIP checks except concrete dependency remain CLI-only
program correlations. Plugins do not load baselines or CLI architecture
configuration, and they always use the default naming conventions
(`srp.orchestrator_suffixes`, `isp.wiring_aggregate_suffixes`, and the `dip`
domain, data-bag, and detail-import lists). Use the CLI for those policies and
for whole-program checks.

## Current limits

Type information improves interface-size analysis today. SRP type findings use
package-wide WMC, TCC, LCOM4, fan-out, and ATFD metrics; strict `god-type` and
`low-cohesion-type` findings are withheld when a package cannot be resolved.
`SOLID-S/mixed-import-clusters` (note severity) groups methods by shared
external import paths and complements LCOM4; it does not replace semantic
review of mixed concerns inside one package. Syntax-only runs retain advisory
checks such as `complex-function`, `mixed-input-surface`, `data-clump`, and
`flag-argument`. `SOLID-S/large-type` applies the same four-signal rule with or
without types, so its findings keep one fingerprint across modes; only the
`min_tcc_percent` cohesion skip needs type information.

OCP’s module-wide checks use canonical `go/types` identities and related
locations. In syntax mode, only local AST signals such as large type switches
are available; repeated interface, discriminator, factory, and concrete-
parameter checks require a complete package type graph.

Baseline v5 is the canonical write format, while v4 remains readable for an
explicit annotated migration. Legacy YAML and rule-ID aliases remain rejected.

The [Tunnel server calibration](docs/calibration/tunnel-server.md) provides an exhaustive reviewed-site manifest, positive/corrected controls and a read-only live comparison. Its four contract checks remain experimental.
