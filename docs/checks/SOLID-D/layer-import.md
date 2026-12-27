# SOLID-D/layer-import

Reports a direct import that crosses a configured package boundary. The finding points to an import declaration and names the importing package and its dependency.

## Product contract

- Maturity: **stable**. The check needs a named layer or both logic and implementation package lists. Without either policy it emits no findings.
- Analysis modes: equivalent in syntax, auto, and types modes.
- Surfaces: standalone CLI only because the check performs program correlation.
- Evidence names the matched source construct; metrics record measured values, configured thresholds, and comparators. Fingerprints use the check ID, portable path, subject, and identity, never the message or measured counts.
- A logic package may not import a configured `architecture.implementation_packages` pattern or a built-in detail import. The built-in list defaults to `database/sql`, `database/sql/driver`, `net/http`, and `os/exec`; `dip.detail_imports` replaces it with exact import paths when set.

[Named layers](../../architecture.md) may independently forbid direct import patterns or imports from another layer. Composition roots remain exempt. Multiple matching restrictions produce a single finding with the original import identity. Explicit bans include data-only uses of `net/http`.

## Examples

Evaluation case `stable-layer-import` uses [the orders policy](../../../testdata/evaluation/architecture/policy.yml). Its layer forbids exactly `net/http`.

- Positive: [the orders package](../../../testdata/evaluation/architecture/positive/orders.go) imports `net/http` for `http.StatusOK`. The explicit restriction covers constants.
- Clean: [the boundary case](../../../testdata/evaluation/architecture/negative/orders.go) imports `net/http/httptest`. An exact pattern covers neither that subpackage nor its transitive imports. Use `net/http/**` to cover the whole tree.

## Limitations and remediation

Check the layer assignment before moving code. If a dependency belongs to an adapter, move the import there and wire it at the composition root. For intentional debt, add a reason-bearing `//solidlint:ignore SOLID-D/layer-import ...` on the reported import or use an annotated baseline v5 entry.

Under the logic-package policy, `net/http` status constants, `Header` value manipulation and `CanonicalHeaderKey` alone do not trigger a finding. The check considers every alias, including imports written with raw string literals. Any use of request or response types, clients or handlers still counts. Dot and blank imports remain conservative. A named layer's explicit ban always applies.
