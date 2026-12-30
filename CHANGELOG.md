# Changelog

## Unreleased

## v1.4.0

- Add [MCP review sessions and paged evidence](docs/mcp.md). Clients can keep independent review handles and request compact sections. Existing successful calls retain their original format by default.
- Follow [typed dependencies](docs/dependency-flow.md) through fields, constructors, callbacks and delegated calls. Newly discovered paths to existing stubs can now require review with no new lint fingerprints.
- Add [six semantic queries](docs/queries.md) for change planning, editing context, similar implementations, policy, affected callers and tests.
- Add [consolidated review](docs/change-review.md), extended snapshots, ranked simulations and seven advisory change diagnostics. Opt in to enforcement per diagnostic. Recreate snapshots after switching builds.

## v1.0.0

### Upgrading from v0.8.0

- The [v1 compatibility contract](docs/compatibility.md) covers CLI behavior, configuration, stable checks, reports, baselines, MCP and plugin settings. JSON v3, fingerprint v4, SARIF 2.1.0 and baseline v5 remain compatible.
- The stable CLI now selects nine checks. `SOLID-D/layer-import` and `SOLID-D/interface-contract` enforce existing policies by default. Run `solidlint check -fail=false ./...` and review the [upgrade guidance](docs/architecture.md#upgrading-from-v080) before enforcing an existing policy. Projects without those policies retain the seven checks that work without configuration.
- Saved agent reviews default to a compact index. Use `-agent-detail=message` for descriptions or `-agent-detail=advice` for the previous expanded rows. Offline explanation still reads v0.8.0 reviews. Recreate verification snapshots after changing builds.

### Analysis and integrations

- Recognize Windows short directory names in Git comparisons and treat a closed output pipe consistently across platforms.
- Build the compatibility Go plugin against the pinned golangci-lint host's dependency graph. Isolate both plugin tests from unrelated linter locks.
- Preserve the private workspace and cancellation settings when auto analysis retries in syntax mode. Handle raw HTTP import paths and multiple aliases in layer checks.
- Follow typed interface arguments through bounded call chains, aliases and simple constructor returns in impact and verification.
- Simulate Git renames and edits to module manifests in private copies of modules, workspaces and local replacements.
- Serve up to four concurrent MCP tool calls with isolated incremental sessions and cancellable package loading.

### Release checks

- Keep text files in LF format on Windows checkouts so Go formatting checks and fixtures match the other platforms.
- Replay upgrades from v0.8.0 against the packaged CLI. Verify the contents, checksums, target metadata and SPDX inventory of all six archives.
- Exclude local plans from release staging and stop if the branch or release inputs change during qualification. Verify the installed CLI and plugin module versions and require the expected violation exit.
- Measure review tokens and record host load and performance regressions in the workflow evaluation runner.

## v0.8.0

- Add compact agent output with severity ordering, coverage summaries and independent row and byte limits.
- Save a versioned review alongside existing reports and explain a unique fingerprint prefix offline.
- Ship a dedicated solidlint skill with a v0.7 fallback and a Go evaluation corpus for comparing architectural changes.
- Group related findings using typed calls, implementations, shared state and dependencies. Include evidence, exceptions and suggested behavior tests in offline explanations.
- Add `context`, `snapshot`, `verify` and Git `impact` to distinguish a removed warning from a resolved risk, lost coverage or newly hidden debt.
- Add `policy`, named architecture layers and experimental interface contracts. The stable profile still selects seven checks. The all profile gains `SOLID-D/interface-contract`.
- Compare Go source patches in private copies with `simulate`. Serve seven local review tools over MCP stdio. Add versioned workflow schemas, migration guidance and measurements.

## v0.7.0

- Reuse workspace analysis in watch and the new stdio language server. Cache verified base findings for repeated Git comparisons.
- Add guided setup, pull request annotations, fork-safe GitHub reporting and read-only threshold tuning.
- Show affected findings in threshold comparisons. Distinguish method verbs from lookalike names such as Settings in consumer-role.
- Avoid recommending a single narrower constructor role for parameters stored in multiple fields. Recognize dependencies forwarded to imported structs.

- Share concurrent cache digest work and reuse parsed source bytes. Add opt-in stage timings and multiple output files per scan.
- Add Git comparisons for affected packages and new fingerprints, watch mode, expanded diagnostics and detailed baseline diffs.
- Add setup templates, a reusable GitHub Action, integration diagnostics, GitHub annotations, Markdown summaries and policy evaluation.

## v0.6.0

- Allow ISP consumer analysis to use an independent package scope, including configuration and calibration support.
- Require Go 1.26 and update golang.org/x/tools to v0.53.0.

## v0.5.0

- Add experimental typed checks `SOLID-L/discarded-read`, `SOLID-L/noop-deadline`, `SOLID-I/constructor-role`, and `SOLID-S/transport-workflow`; stable remains seven checks, JSON v3 and fingerprint v4 remain unchanged.
- Calibrate concrete dependencies, aggregate mapping, composed interfaces, carrier field flows, delegated facades, typed enum clusters and optional capability assertions using exhaustive Tunnel report controls. Data-only HTTP status/header imports remain quiet; behavioral transport imports stay eligible.
- Add optional exact-name `isp.execution_methods` policy, default empty, with configuration schema and cache-key coverage. Add portable per-site fixtures, executable reader/deadline contract probes and a read-only live before/after verifier.

## v0.4.0

- Fix `fail_level` in the configuration file being ignored for the exit code; `-fail-level` still takes precedence.
- Fix rule-family suppressions such as `//solidify:ignore SOLID-I reason`, which passed validation but suppressed nothing; a family now matches every check of that rule. Accept the `//solidlint:ignore` spelling and add file-level `//solidlint:ignore-file <ID> <reason>` directives (`solidify:` spellings remain supported).
- Make syntax-only and ill-typed analysis agree with typed analysis on stable checks: `SOLID-O/type-dispatch` applies its `go/`, `encoding/`, `reflect.` and `ocp.allow_dispatch_types` allowlists to syntax sources, and `SOLID-S/large-type` uses the same four-signal rule, severity, and fingerprint in every mode instead of a bare method count.
- `SOLID-O/concrete-parameter` no longer reports parameters whose type is declared in the analyzed package or that are passed by value.
- Add naming-convention keys `srp.orchestrator_suffixes`, `isp.wiring_aggregate_suffixes`, `dip.domain_packages`, `dip.data_bag_suffixes`, and `dip.detail_imports`; defaults are unchanged. Misspelled nested YAML keys now report their line number.
- Key the cache on an explicit list of policy settings, key standard-library and `go.sum`-pinned imports by the Go release and module files instead of walking their exported APIs, run `go env` once per process, and remember the executable digest; `-cache-debug` reports `api_digests`. Entries written by earlier versions are not reused.
- Print text findings relative to the working directory, name the effective profile and check count in the discovered-config notice, and add `-quiet` and a repeatable `-threshold key=value` flag.
- Discover `.solidlint.yml` (now preferred) as well as `.solidify.yml`; a directory holding both is a configuration error.
- Show a check-specific before/after example and legitimate exception for every check in `checks explain`.
- Move `## Unreleased` entries under the new version when publishing (`scripts/rollover-changelog.sh`). CI now pins golangci-lint, govulncheck, and GoReleaser, cancels superseded runs, bounds every job's time, and uploads self-scan SARIF to code scanning.
- Remove unused internal entry points and `check-run.sh`; `go test -short ./...` skips the E2E tests that need network access.
- Fix a stack overflow on self-referential function types such as `type stateFn func(*lexer) stateFn`, and make SRP method order and data-clump reporting independent of package load order so repeated runs produce identical output.
- Qualify only colliding finding identities (`receiver=`, then `occurrence=`) instead of aborting the run; all other fingerprints are unchanged.
- Keep generated declarations in type information so packages using generated code, and their importers, retain typed checks; exclusions re-type-check only affected packages and fall back to loaded types with a warning.
- Detect standard-library packages with the active Go toolchain rather than the GOROOT recorded at build time, which misreported stdlib types in prebuilt binaries.
- Resolve relative patterns such as `./...` from the current directory, and count calls to later-declared methods when computing LCOM4.
- Speed up large packages and cold caches: near-linear data-clump pairing, no per-entry fsync, shared import digests, and constant-time finding ownership. Cache entries are now keyed by the exact executable, and `-cache-debug` no longer changes the cache key.

## v0.3.0

- Invalidate package cache entries when only a dependency's method set changes, and bump the cache format so older entries are not reused.
- Keep `syntax` and `auto` analysis running on ordinary type errors with the syntax-capable checks, report per-package type completeness in `stats`, and keep `-analysis=types` strict.
- Stop expired baseline entries from suppressing findings: an entry expires at the start of the UTC day after its `expires` date, and `-baseline-expired=warn|error` selects the policy.
- Add top-level `help`, before/after examples and legitimate-exception guidance in `checks explain`, and a reasoned coverage status for every check in `stats`.
- Load only the package information the selected checks need, without dependency syntax or type-info bodies.
- Add stable evaluation cases for embedding, generics, adapters, generated files, and platform-specific files, and give the race, E2E, and plugin gates exclusive ownership.
- Update `golang.org/x/tools` to v0.49.0.

## v0.2.0

- Add selection-before-execution plans and structural stats so disabled runner groups do not execute and cache behavior is inspectable.
- Add `check`, `checks list/explain`, `config init/validate/schema`, `stats`, and explicit baseline `init/diff/update/prune` commands while preserving legacy CLI invocation.
- Add annotated baseline v5 writes with v4 read compatibility; newly accepted findings require a review reason, and generic suppression edits are no longer advertised as safe fixes.
- Unify CLI/plugin snapshots, cache package and program groups, and move JSON/SARIF rendering into `internal/report` without changing result JSON v3, fingerprint v4, or SARIF 2.1.0 contracts.
- Add stable-rule evaluation evidence and fast/full/release quality tiers. No check IDs, default severities, or rule heuristics changed.
- Add the `calibration` profile with the high-precision `SOLID-I/consumer-role` and `SOLID-I/unused-dependency` checks, and guarded release publishing scripts.

## v0.1.0

- First automated release of the conservative seven-check stable profile.
- Twenty additional checks remain available through explicit experimental opt-in.
- JSON schema v3, baseline and fingerprint v4, and GolangCI-Lint v2.12.2 integrations.
