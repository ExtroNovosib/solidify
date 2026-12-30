# Following a dependency to an existing stub

A new caller can reach a panic without creating a new finding. Suppose
`UseRepository(r Repository)` calls `r.Save()` and `(*ReadOnlyRepository).Save`
already has a stub-implementation finding.

```go
type publisher struct{ store Repository }

func (p publisher) send() error { return UseRepository(p.store) }

func Publish() error {
    return publisher{store: &ReadOnlyRepository{}}.send()
}
```

Adding `Publish` leaves the original finding fingerprint intact. In this
example `solidlint check -new-from=HEAD` reports zero new findings.
`solidlint impact -from=HEAD` and `solidlint verify -before=before.json`
report `REVIEW_REQUIRED` when the revision or snapshot predates that path.
Follow the field assignment, receiver call, field read, consumer argument,
interface call and selected stub in the evidence. Run a test that calls
`Publish` with the configured repository and asserts the write took place.
Static verification leaves behavior `untested`.

## Reading the evidence

| Strength | Evidence | Review action |
| --- | --- | --- |
| `observed` | Typed assignments and calls connect a concrete receiver to an existing stub finding. | Test the reported entry point with that receiver. Static reachability does not establish runtime execution. |
| `possible` | A known hazardous candidate reaches an ambiguous assignment, return or indirect call. | Exercise both the candidate and a working implementation, including each branch that selects one. |
| `unresolved` | An input or invocation lacks a concrete target. | Inspect the call site and the composition root. Supply the actual factory or callback in a test. |
| `truncated` | Recursion or a traversal limit stopped inspection. | Inspect the reported boundary and test a path that crosses it. |

The expanded review includes the strength, reason, location and suggested
test. Existing v1 risk arrays retain observed, fingerprint-backed paths.
Other strengths travel in symbol evidence and limitations. Comparison
reasons flag newly possible paths, new truncations, and a previously
resolved entry point and interface method that lose coverage to an
unresolved target. Unchanged ambiguity alone does not demand review.
Line movements leave path identities intact. Multiple calls still count.

## Scope and limits

The analysis uses complete Go types in the selected packages. It follows
keyed and positional literals, field assignments, copies, local pointers,
nested and embedded fields, method selection and delegation. Separate
instances keep separate dependencies. Explicit returns carry their result
position through constructors and factories, including across selected
packages. The analyzer follows local function aliases, bound methods,
method expressions and closures when it sees their invocation. Merely
passing a callback to a function that ignores it supplies no call evidence.

Conditional assignments and multiple returns can yield alternatives.
Escaped pointers, dynamic containers, reflection, concurrency, external
code and arbitrary aliasing can leave the result incomplete. The analysis
does not model branch feasibility or scheduling. Syntax-only analysis and
incomplete packages in auto mode provide no typed dispatch evidence.

Traversal stops at eight nested calls and 100,000 visits per analysis.
Evaluating expressions, copying fields, entering callbacks and inspecting
candidates consume the same budget. Each merge retains at most eight
alternatives and provenance is bounded at sixteen steps. Implementation
discovery separately checks up to 250,000 candidate pairs.

The [fixture](../testdata/evaluation/dependency-flow/) and
[CLI test](../internal/cli/flow_integration_test.go) reproduce the panic
and check a working writer in an isolated Git repository. Run both the
static comparisons and the behavior tests with the following command.

```sh
go test ./internal/analyzer ./internal/cli -run '^TestDependency'
```
