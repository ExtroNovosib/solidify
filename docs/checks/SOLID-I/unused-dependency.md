# SOLID-I/unused-dependency

Reports an exported injected interface field that is never consumed in its
package, including a short field-to-field assignment chain that ends at an
unread collaborator field.

## Product contract

Maturity: **experimental**

Analysis modes: types required; unavailable in syntax-only mode and withheld
for incomplete packages in auto mode.

Surfaces: standalone CLI and both GolangCI plugin modes.

The check uses `isp.consumer_packages` as its package filter. An omitted or
empty list inherits `architecture.logic_packages`. It skips composition roots
and wiring aggregates: exported types whose names end in `Bundle`, `Deps`,
`Dependencies`, or `Stores`. `isp.wiring_aggregate_suffixes` replaces that
suffix list when set. The check follows direct struct-field transfers within
the package. Assigning a dependency to a field declared in another package
counts as consumption because readers there are outside the local analysis.
The receiving field can still be reported when its own package is analyzed.
Calls, returns, local variables, and unresolved flows also count as consumption.

## Examples

Positive: [unused-flow unit fixture](../../../internal/analyzer/isp_consumer_test.go)

Clean: [consumed-flow unit fixture](../../../internal/analyzer/isp_consumer_test.go)

Cross-package forwarding: [wiring and application fixture](../../../internal/analyzer/isp_flow_test.go)

```go
type Ports struct {
	Unused Store
}

// No consumer ever selects or forwards Ports.Unused.
```

## Evidence and configuration

Use `profile: calibration` to select this check together with
`SOLID-I/consumer-role`. Findings identify the owning type, field, and named
interface, and carry `flow=unread` in their evidence. Disabled checks,
selected profile, architecture filters, suppressions, and baseline v5 filtering
remain authoritative.

## Limitations and remediation

The analyzer intentionally does not attempt whole-program alias analysis. A
dependency passed through an unknown helper is considered live. Remove a truly
unused constructor/dependency-bag field and its composition assignment; do not
delete an interface operation that has other consumers. For intentional future
wiring, document the reason with a narrow suppression or baseline v5 entry.

Receiver-owned state is analyzed per member, including nested dependency bags and known local helper flows. Passive carrier values passed to consumers or returned externally are handled conservatively when their use cannot be attributed to a receiver. Names such as `Ports` or `Stores` do not establish consumption by themselves. Unknown externally escaping bags are outside the precise receiver-owned analysis; unused siblings of a demonstrably consumed member remain reportable.
