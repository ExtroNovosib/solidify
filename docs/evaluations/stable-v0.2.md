# Stable profile evaluation — v0.2

Manifest revision `stable-v0.2-r3` in `testdata/evaluation/stable-v0.2.json` includes the [architecture review](architecture.md).

Reproduce the adjudication gate with:

```sh
go test ./internal/analyzer -run '^(TestPrecisionCorpus|TestStableEvaluationManifestCoverageAndVerdicts|TestStableEvaluationEdgeStyles)$' -count=1
```

## Results

| Check | Positive case | Negative case | Result |
|---|---|---|---|
| `SOLID-S/large-type` | `stable-large-type` | threshold-boundary service | pass |
| `SOLID-S/data-clump` | `stable-data-clump` | five-parameter pair | pass |
| `SOLID-O/type-dispatch` | `stable-type-dispatch` | four-variant boundary | pass |
| `SOLID-I/fat-interface` | `stable-fat-interface` | eight-method boundary | pass |
| `SOLID-I/usage-ratio` | `stable-usage-ratio` | full three-method consumer | pass |
| `SOLID-I/stub-implementation` | `stable-stub-implementation` | meaningful implementation | pass |
| `SOLID-D/concrete-dependency` | `stable-concrete-dependency` | same-package collaborator | pass |
| `SOLID-D/layer-import` | `stable-layer-import` | exact ban excludes a subpackage | pass |
| `SOLID-D/interface-contract` | `stable-interface-contract` | embedded method set exactly matches allowlist | pass |

## Review notes

The verdict harness selects the stable CLI profile. The two policy cases share the [same configuration](../../testdata/evaluation/architecture/policy.yml) for both module roots. They require complete check coverage even when the expected result is empty. The other seven cases use no architecture settings.

- False-positive review: the negative corpus covers numerical boundaries, cohesive repeated inputs, full interface use, meaningful implementations, and same-package concrete construction. None emits its paired stable check.
- False-negative review: each positive case names the expected check ID, portable path, and subject. The gate fails if that exact finding disappears, moves unexpectedly, or changes identity ownership.
- Known limits remain documented per check: generated/framework surfaces, closed protocol dispatch, migration adapters, composition roots, and dependency-owned interfaces require human context.
- This report records heuristic evidence, not a claim of semantic proof. A maturity change still requires a separate manifest revision and reviewed corpus update.

## Edge-style matrix

The following counts are machine-observed from the versioned fixture roots in
`stable-v0.2.json`. They are regression accounting for these small fixtures;
they do not make an external-project review claim.

| Source style | Expected result | Observed false positives | Observed false negatives |
|---|---|---:|---:|
| Embedding | one `SOLID-I/fat-interface` finding on the nine-method aggregate | 0 | 0 |
| Generics | one `SOLID-I/fat-interface` finding on the generic nine-method port | 0 | 0 |
| Adapter boundary | no finding on a one-capability adapter | 0 | 0 |
| Generated source | no finding from a generated wide interface | 0 | 0 |
| Platform-specific source | no finding with the host-selected build-tag file | 0 | 0 |
