# Semantic queries

Use a query to inspect a declaration before an edit. Clean declarations are
eligible, including those with no findings. The commands read the current Go
build and leave source files untouched.

```sh
solidlint edit-context -symbol=Store.Read ./...
solidlint plan-change -symbol=example.org/shop/orders.Reader -operation=split_interface -tests ./...
solidlint similar -file=orders/store.go -line=37 ./...
solidlint rules -package=example.org/shop/orders ./...
solidlint blast-radius -symbol=Store.Read ./...
solidlint affected-tests -from=HEAD ./...
```

Use a full import path and declaration name, a receiver-qualified method or
a unique suffix. Ambiguous names return candidate names. A repository-relative
`-file` with a positive `-line` selects the smallest enclosing declaration,
including lines inside a body. For `affected-tests`, omit `-line` to cover the
entire file. Files and package patterns must be part of the selected build.

Use `-format=json` for structured records or `-format=agent` for a compact
page. `-sections` takes a comma-separated selection, such as
`-sections=target,consumers`. Continue with the returned `-cursor` and the
same query options. Check the coverage and limitations sections before
treating missing evidence as significant.

An agent summary can fit only the declaration on the first page. For
implementation advice, select `-view=detail -sections=plan,edits` on
`plan-change`. The standard Go build selection still applies. From this
repository's root, target the nested fixture module by directory.

```sh
solidlint plan-change -profile=all -symbol=Repository -operation=split_interface \
  -format=agent -view=detail -sections=plan,edits testdata/violations
```

## Planning and context

`edit-context` shows the definition and signature, field accesses, methods,
typed dependencies, consumers, related findings and risks when available.
The `from` declaration depends on `to`. A potential edge records a candidate,
such as a matching interface implementation. Add `-tests` to include tests
and helper functions in the search.

`plan-change` adds review sites, compatibility guidance, package policy and
a validation checklist. The `edits` section starts with the declaration,
then lists related sites to inspect. Consumer method lists describe observed
uses. Keep any additional behavior required by the public contract.

| Operation | Inspect first |
| --- | --- |
| `modify_signature` | Arguments, results, function values and interface declarations |
| `add_method` | Existing and promoted methods, implementers and test doubles |
| `remove_method` | Callers and contracts that still require the method |
| `split_interface` | Method subsets by consumer and contract ownership |
| `extract_type` | Cohesive fields, mutation and initialization |
| `extract_method` | Inputs, results, cleanup and error handling |
| `move_symbol` | Visibility, import direction, package cycles and layer policy |
| `replace_dependency` | Required behavior, wiring and lifecycle |
| `introduce_interface` | Consumer calls and compatibility of existing concrete types |
| `change_implementation` | Public behavior, side effects and regression tests |

## Examples and architecture rules

`similar` compares declarations of the same kind. A shared contract contributes
50 points, overlap in used methods 40, shared method signatures 30, structural
overlap in fields or parameters and results 15, and shared dependencies 10.
Each category contributes once. Constructor shape, a shared configured role
and a shared receiver can add 10, 8 and 5 points respectively after a match.
Each match explains its score. Ties use qualified names. Review the behavior
of a candidate before reusing its design.

Tests, generated files and vendor examples are omitted by default.
`-tests`, `-include-generated` and `-include-vendor` can include examples
available in the loaded packages. These flags preserve configured exclusions,
build tags and package selection. No additional vendor tree is scanned.

`rules` accepts a package, declaration, file and line, or no selector for all
loaded packages. It separates configured [architecture policy](architecture.md)
from advisory guidance and identifies unavailable policy. Import evidence
shows the actual source location, target layer and whether the import crosses
a configured restriction. Composition roots retain their exemptions. Contract
records include the owner, allowed methods and verification status. Use
`solidlint check` to enforce enabled checks.

## Reachability and tests

`blast-radius` follows reverse dependencies. Direct and transitive paths show
observed references. Potential paths can involve interface dispatch, method-set
matches or function values. Each witness runs from a consumer back to the
selected declaration. Breadth-first traversal chooses a shortest observed path
when available, otherwise a shortest candidate path. The search stops at
12 edges per path or 50,000 inspected edges and reports truncation.

`affected-tests` loads internal and external tests automatically. It follows
helpers to typed top-level `Test…(*testing.T)` entry points. Tests are classified
as direct, indirect through a helper or other declaration, or potential.
A changed test can be its own target. Suggested `go test -run` commands are
printed only for safe package and test names. The query never executes them.

```sh
solidlint affected-tests -symbol=Store.Read ./...
solidlint affected-tests -file=orders/store.go ./...
solidlint affected-tests -from=HEAD -format=json ./...
```

Revision comparison covers tracked changes and untracked Go files. Deleted,
excluded or unavailable files have no current declaration to trace and are
reported separately. `no_observed` means the selected build yielded no
matching path. `unknown` means incomplete evidence prevents that conclusion.
Check `partial` even when matches exist. Runtime dispatch, reflection,
external consumers, other build configurations and actual test execution
remain outside this evidence. Run the broader test suite before shipping.

See [MCP tools](mcp.md) for the corresponding read-only requests.

