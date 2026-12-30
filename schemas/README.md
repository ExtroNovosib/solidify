# Bundled schemas

`sarif-schema-2.1.0.json` is the official OASIS SARIF 2.1.0 Errata 1
schema, pinned from:

https://github.com/oasis-tcs/sarif-spec/blob/main/sarif-2.1/schema/sarif-schema-2.1.0.json

It is bundled so `make sarif-check` validates reports without depending on
network availability.

`solidlint-result-v3.schema.json` strictly describes solidlint's JSON result
format, including typed nested objects and fingerprint version 4 identity.

`solidlint-agent-v1.schema.json` describes a saved filtered review for
`explain -from-report`. Resolve its references to the local
`solidlint-result-v3.schema.json`. The `findings` array uses that schema
unchanged. Each full fingerprint keys one entry in `details`. Look up its
package in `modules` for the module import path (empty outside module mode).
The stage totals count surviving findings. Files excluded before checks
never contribute to the initial count. Only the `review` kind with
the `explain` capability is supported. Optional `groups` link related
findings by fingerprint and include supporting source locations.

The workflow schemas use JSON Schema Draft 2020-12. For offline validation,
register the files in this directory under their declared `$id` values
so relative references resolve locally. The CLI tests in `make schema-check`
exercise these contracts against real command output.

| Schema | Output |
| --- | --- |
| `solidlint-page-v1.schema.json` | Semantic query JSON and paginated MCP evidence. Section and reference identify each record. Payloads vary by section. |
| `solidlint-review-v1.schema.json` | `review` records full check and requested comparison stages, advisory diagnostics and alternatives. |
| `solidlint-snapshot-v2.schema.json` | `snapshot -extended` adds routine body digests and complexity to a full snapshot. |
| `solidlint-simulation-v2.schema.json` | `simulate -ranked` adds file counts, comparative evidence and an optional recommendation. |
| `solidlint-snapshot-v1.schema.json` | `snapshot -out` saves a full review, source digests, thresholds, hidden findings and a relationship index. |
| `solidlint-verification-v1.schema.json` | `verify` and `impact` share a verdict, finding changes, risk paths and API and dependency changes. |
| `solidlint-simulation-v1.schema.json` | `simulate` returns either a verification result or an error for each candidate. |
| `solidlint-context-v1.schema.json` | `context` includes the resolved policy, analysis coverage and selected relationships. |
| `solidlint-policy-v1.schema.json` | `policy` emits the same policy object embedded in context. The filename versions this shape. It has no `schemaVersion` field. |
| `solidlint-relationships-v1.schema.json` | Snapshots and context share this index of groups, risk paths, symbols and limitations. |

`solidlint-config-v1.schema.json` is generated deterministically from the same
threshold and check registries used by runtime validation. `solidlint config
schema -format=json` emits the same document, and `make schema-check` guards
against drift.

`solidlint-baseline-v5.schema.json` describes annotated debt entries with
portable fingerprints, check IDs, paths, subjects, required review reasons,
and optional owners and expiry dates. Runtime readers retain baseline v4
compatibility, but every new write is canonical v5.

Schema ownership is split by artifact: `internal/report` owns result JSON and
SARIF encoding, `internal/config` owns config introspection, and
`internal/baseline` owns baseline validation and canonical writes.
