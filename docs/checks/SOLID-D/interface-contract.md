# SOLID-D/interface-contract

## Product contract

- Maturity: **stable**. The default severity is warning. The check emits no findings without `architecture.contracts`.
- Analysis modes: requires complete types for the owner. Syntax mode cannot verify a contract. Auto mode omits owners with incomplete types.
- Surfaces: standalone CLI only. Neither GolangCI-Lint plugin loads architecture policy.

Each [architecture contract](../../architecture.md) names an exact owner import path, interface and allowlist of method names. Solidlint checks the resolved method set, including embedded interfaces. It reports each unauthorized method on the contract declaration. A type alias to another package's named interface reports the resolved owner. Replacing the interface with another kind of type or removing it from a loaded owner also violates the contract. A missing declaration is reported on the package name.

## Examples

Evaluation case `stable-interface-contract` uses [the orders policy](../../../testdata/evaluation/architecture/policy.yml). The [positive fixture](../../../testdata/evaluation/architecture/positive/orders.go) embeds `io.ReadCloser`, adding an unauthorized `Close`. The [boundary fixture](../../../testdata/evaluation/architecture/negative/orders.go) embeds `io.Reader` and exactly matches the allowlist.

For an owner of `example.com/orders`, an interface named `Reader` and `allowed_methods: [Read]` this change requires review.

```go
// Positive: adding Delete broadens the contract.
type Reader interface {
    Read() error
    Delete() error
}
```

```go
// Clean: only the consumers that delete need this second role.
type Reader interface { Read() error }
type Deleter interface { Delete() error }
```

## Limitations and remediation

The allowlist places an upper bound on method names. This check does not require every listed method, compare signatures or infer an owner from an unrelated same-named interface. An owner outside the selected packages, an excluded or generated declaration, or missing type information leaves the contract unverified. Run `solidlint policy -format=agent ./...` to inspect coverage.

Restore ownership and split unrelated capabilities, or review the contract with consumers before updating the policy. For accepted debt use a reviewed baseline v5 entry or `//solidlint:ignore SOLID-D/interface-contract reason` on the reported declaration.
