# solidlint v1 compatibility contract

This contract applies starting with v1.0.0. The upgrade reference is
v0.8.0. Pin the tool version, Go toolchain, build tags and scan targets
when comparing findings.

## What v1.x preserves

| Interface | Guarantee |
|---|---|
| CLI | Existing documented commands, flag spellings and meanings remain accepted. Bare targets continue to mean `check`. A successful check exits 0, a finding at the configured failure threshold exits 1 and invalid input or failed analysis exits 2. `-fail=false` suppresses the finding exit only. The default failure level is `warning`. |
| Configuration | Continue reading [config v1](../schemas/solidlint-config-v1.schema.json) and the existing `.solidlint.yml` and `.solidify.yml` names. Preserve explicit enables, disables, severity overrides, exclusions and the documented scope of reason-bearing suppressions. |
| Stable checks | Keep published stable IDs and rule families. Never reuse an ID for a different check. Changes to stable selection, severity defaults or thresholds require a minor release, release notes, calibration evidence and migration guidance. |
| Findings | Keep [JSON v3](../schemas/solidlint-result-v3.schema.json), fingerprint v4 and SARIF 2.1.0 with `partialFingerprints["solidlint/v4"]`. The same finding identity in the same scope uses the same key across these formats. Preserve repository-relative source locations when the source belongs to the scan root. |
| Baselines | Continue reading v4 and [v5](../schemas/solidlint-baseline-v5.schema.json). Write v5 through explicit baseline operations. Scans never rewrite accepted debt. New identities and expired entries remain visible unless a separate policy filters them. |
| Agent integrations | Continue offline explanation of supported [review v1](../schemas/solidlint-agent-v1.schema.json) files. Preserve the documented meanings and verdicts in the [workflow schemas](../schemas/README.md). Preserve the seven [MCP tools](mcp.md), their documented inputs and JSON-RPC stdio lifecycle for the supported protocol version. |
| Plugins | Preserve the documented module import path and package-scoped settings. The CLI remains the authority for program-wide checks. Rebuild a shared object for the exact host and toolchain. |

Existing valid input must continue to work in its documented scope. Changes
that would break a strict schema consumer require a new version alongside
the old contract or a major release. Deprecate a command, flag or supported
format in the changelog with its replacement and a migration example before
removing it in a later major release.

## What can change

A compatible upgrade can still change diagnostics. Correctness fixes can
recover missed findings or remove false positives. Experimental and
calibration checks can change selection or behavior. Review those changes
separately before enabling them in enforcement. A new source path, symbol,
analysis root or target order can change identity. Do not copy a fingerprint
to a different finding to silence it.

Use machine-readable formats for automation. Diagnostic prose, human and
agent preview layout, timing counters, cache files, executable digests and
session-local MCP handles can change. Restart the server and capture a fresh
snapshot for a new build or policy. A saved review supports offline lookup.
It does not establish a comparable before-state. A verification verdict
never substitutes for behavior tests. Internal Go packages and a particular
shared-object ABI are outside this contract.

## Moving from v0.8.0

1. Run `solidlint check -fail=false ./...` on the same revision with both
   builds. Compare IDs, locations, fingerprints and coverage. Keep the
   original baseline unchanged.
2. Review [architecture policies](architecture.md#upgrading-from-v080).
   The stable CLI now selects nine checks. The two additions require policy
   settings. Existing restrictions can produce findings without explicit
   enables. The package plugins still run six stable checks.
3. For saved reviews, use `explain -from-report` for details or select
   `-agent-detail=advice` to retain expanded preview rows. Recreate snapshots
   and check that unchanged inputs compare cleanly under the new build.
4. Review new debt and stale entries with `baseline diff` before an explicit
   update. Keep the prior binary and baseline together for rollback.

## Release evidence

`make check` exercises the schema, mode, precision, cache, CLI, plugin and
publisher contracts. `make release-snapshot` builds the platform archives
and runs `make verify-release`. That verification needs Python 3, Go and the
v0.8.0 Git tag. Run it on a trusted local build. It checks all six archives,
documentation, SHA-256 checksums, SPDX inventories and Go build metadata,
then runs the native packaged CLI against a disposable v0.8.0 consumer.
The replay exercises all analysis modes, an old configuration, cold and
reused caches, finding and SARIF identity, offline explanation, snapshot
compatibility and a new violation beside accepted debt.

A snapshot tests local build outputs. `make release-consumer-smoke` tests
the specific module revision selected by `SOLIDLINT_VERSION` using fresh
Go caches and checks which module version the plugin host actually linked.
A passing smoke test for an older tag cannot qualify unpublished changes.
The publisher checks the pushed commit before tagging. The tag workflow
repeats the smoke test against the tag. See [release commands](../README.md#canonical-validation-gate).
