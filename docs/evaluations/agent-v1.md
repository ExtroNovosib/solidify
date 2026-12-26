# Evaluating the solidlint v1 agent workflow

This is a local candidate evaluation on Go 1.26.12, darwin/arm64. The reference
build is the local v0.8 implementation on top of v0.7.0 (`7ac3389fafc9`).
Neither label identifies a published release. The evidence below separates
static conclusions, Go behavior tests and a small agent trial.

## Fixed controls

Run from the repository root with Git and Go on PATH.

```sh
go test ./tests/integration -run '^TestAgentEvaluation$' -count=1
go test ./tests/e2e -run '^TestAgentWorkflowProcess$' -count=1
go test ./internal/analyzer -run '^TestRelationship' -count=1
go test ./internal/cli -run '^Test(Snapshot|Impact|Candidate|Simulate|MCP)' -count=1
make schema-check
```

The [manifest](../../testdata/evaluation/agent/manifest.json) drives
independent copies. In the typed all-profile run the observations were

| Variant | Findings | Evidence and outcome |
|---|---:|---|
| Original | 10 | One investigation links the consumer and two stubs. Focusing on Save requires review. |
| Narrow | 9 | The usage finding disappears. The reader still satisfies the smaller interface and the behavior probe still observes a panic. Review required. |
| Caller | 10 | New fingerprints remain empty. Impact identifies the caller, consumer and concrete stub. The probe observes the panic. |
| Split | 7 | Static comparison passes. The reader cannot act as a writer and a real writer receives the expected value. |
| Clean | 0 | No targeted risk or introduced finding. |

Additional tests exercise all five families, overlapping contracts, aliases,
generics, promoted methods, intentional adapters, a cohesive type and
identically named types in different modules. Controls cover changed
suppressions, exclusions, expired and newly accepted debt, line shifts,
renames, reduced type coverage, an unrelated regression and independent
simulation order. The stdio client exercises discovery and all seven tools.
These cases bound what the tests demonstrate. They do not measure recall on
arbitrary programs or prove runtime reachability.

## Sampling and reproduction

Use trusted module copies with all dependencies available locally. The
[runner](../../scripts/evaluate-agent-workflow.py) uses the Python standard
library. It copies each input into a temporary directory, disables the Go
proxy and workspace discovery, clears GOFLAGS and supplies a temporary
module declaration for the clean fixture. It emits aggregate data and
file names. Review these for sensitivity before sharing results.

```sh
go build -o /tmp/solidlint-candidate ./cmd/solidlint
python3 scripts/evaluate-agent-workflow.py /path/to/previous /tmp/solidlint-candidate \
  /path/to/cmp /path/to/chi testdata/violations testdata/clean > results.json
```

Both public modules came from local module cache copies. Revisions are the
Git origins in the cached version metadata. Before running diagnostics,
inspect the first two non-test Go files in lexical order outside testdata,
hidden and underscore directories. The observations for this sample were

| Module | Sample | Comparison with the stable typed scan |
|---|---|---|
| google/go-cmp v0.7.0 at `9b12f366a942ebc7254abc7f32ca05068b455fb7` | `cmp/cmpopts/equate.go` and `ignore.go` | The paired precision helpers delegate to one implementation. Validation panics in the filter constructor guard invalid inputs. Neither file triggered a warning. The five findings elsewhere included two in test-structure helpers. |
| go-chi/chi v5.3.0 at `3b171578ca44dfd75ca3c5cbddc7b44c600a7b49` | `chain.go` and `chi.go` | The chain composes handlers and delegates execution. The broad Router interface is a real observation and an intentional public convenience API. A split needs consumer evidence. The other warning concerned the size of Mux. |

No clear missed smell emerged from these four files. Treating every wide
public interface as requiring a change would overstate the result. No
representative rate of misses or false positives can be inferred from this
sample. Real projects were scanned at rest. The direct-path experiment
uses a controlled edit in the fixed corpus.

## Matched agent replay

Two fresh agents each reviewed the same two pending changes using
gpt-6.3-astra at medium effort, a five-minute budget, the same tools and
Go version, and separate copies of the same Git commit
(`06f8da5b1a4e167f646e51c3af140e35058c3f0c`). Each received the corresponding
binary and skill. The task was to preserve the signature of Publish, update
the provided store safely, check the held label and unknown fallback, add
focused tests and make only justified design changes.

To recreate the starting tree, use an empty private directory and a local
Git identity. Run from this repository root.

```sh
fixture="$PWD/testdata/evaluation/agent/replay"
trial=$(mktemp -d)
for name in state.go store.go go.mod; do cp "$fixture/$name.txt" "$trial/$name"; done
git -C "$trial" init -q
git -C "$trial" add state.go store.go go.mod
git -C "$trial" -c user.name=trial -c user.email=trial@example.org commit -qm fixture
git -C "$trial" apply "$fixture/pending.patch"
```

The committed tree is `30ec3089b7edef18ffd27bbeb7d88972d68e85c4`.
Commit timestamps can differ. Keep the pending changes unstaged.

| Recorded by the agents | v0.8 | Candidate |
|---|---:|---:|
| Elapsed seconds | 119 | 157.5 |
| Tool batches | 10 | 10 |
| Completed scans | 4 | 7 |
| Cache access retries | 1 | 1 |
| Additional architecture queries / offline explanations | 0 / 0 | 2 / 1 |
| Investigation bytes received | 21,778 | 22,920 |
| Separately saved bytes | 27,453 | 92,397 |

Both reproduced the original panic and passed focused and full Go tests
after editing. The earlier workflow saw zero new findings. Its patch
removed exported methods and changed the Submit function type, taking the
full gate from three warnings to zero. The candidate identified the
direct path to the stub and fixed Publish without API changes. Verification
and impact passed. The full gate still returned 1 for three pre-existing
warnings. A direct call using the reader remains unsafe.

A separate reviewer saw only the starting source and anonymous patches.
The reviewer preferred the smaller candidate edit for preserving compatibility,
retaining the working label switch and adding empty-value coverage. The
other patch prevents a wider class of misuse, but introduces a new interface
and breaks existing callers outside the requested change. Both handle a nil
store. Review took 5.2 seconds for the pair and involved no additional test
execution. This is one matched trial. The agents chose different cache
workarounds and command sequences. Saved artifacts overlap previews. Model
token counts were unavailable. No claim of end-to-end savings follows.

## Output sizes and costs

For each module the runner compares full stable typed JSON and exits,
then requests five complete rows with a separate agent report. For a
nonempty result it explains the first canonical fingerprint offline. The
lookup reads the saved file with no Go workspace reload. The runner also
compares default text and exits cold, warm and after a one-line edit.
All four samples agreed across builds on these canonical outputs and exits.

| Sample | Canonical JSON bytes | Previous preview | Candidate preview | Candidate report on disk | First offline explanation | Preview plus lookup |
|---|---:|---:|---:|---:|---:|---:|
| go-cmp | 8,734 | 1,927 | 2,980 | 43,726 | 2,728 | 5,708 |
| chi | 2,191 | 580 | 921 | 40,809 | 1,694 | 2,615 |
| Violations | 10,316 | 1,182 | 1,990 | 34,554 | 1,625 | 3,615 |
| Clean | 3 | 221 | 221 | 6,799 | — | 221 |

Median preview size was 1,455.5 bytes versus 5,462.5 for full JSON
(73% smaller) and 881 for the previous compact display (65% larger).
Only the first comparison meets the proposed 50% reduction. The extra
guidance has a real cost. An early go-cmp explanation included unrelated
calls inside dispatch functions and used 34,208 bytes. Restricting that
evidence to the dispatch sites and variants reduced it to 2,728. One
lookup took 17, 19 and 11 ms respectively in the final instrumented sample.
The empty JSON result is cheaper than a coverage summary. Use byte limits
and fetch details on demand.

## Performance investigation

Each pair starts with independent empty solidlint caches, reuses them,
then prepends a blank line to the same file. The Go and OS caches are
shared. Order alternates by pair. Three pairs on the shared machine gave
these median wall times in milliseconds, shown as previous → candidate.

| Sample | Cold | Warm | Line shift |
|---|---:|---:|---:|
| go-cmp | 5,125 → 4,754 | 5,520 → 4,263 | 5,451 → 4,996 |
| chi | 4,017 → 5,334 | 5,069 → 3,891 | 5,625 → 4,242 |
| Violations | 2,160 → 2,234 | 1,388 → 2,772 | 1,281 → 2,614 |
| Clean | 532 → 427 | 308 → 303 | 575 → 463 |

The 5% investigation threshold was crossed on chi cold and the warm and
edited violations fixture. Five more pairs with GOMAXPROCS=2 showed
+44.9%, +70.6% and +13.3% for those cases. A separate four-pair diagnostic
run used the same two-worker setting and the runner's optional
`--stages --repeats 4`. On chi cold the median CLI duration rose from
601 to 905 ms, with 523 to 847 ms spent loading and type-checking.
The median per-run time outside that stage fell from 80 to 74 ms.
The warm and edited violations deltas reversed to −7.9% and −13.3%.
Normal scans do not build the relationship index. These observations
localize the largest consistent difference to package loading but cannot
attribute it to a code change. Host load varied substantially. Repeat on
an idle dedicated runner before treating default-path speed as qualified.

For a separate allocation comparison the reference is the checked-in
v0.7.0 source. The intermediate v0.8 build was available as an executable.
Both source runs used GOMAXPROCS=2 and the following benchmarks.

```sh
go test ./internal/analyzer -run '^$' \
  -bench '^Benchmark(RunSelected(Cold|Warm)|WorkspaceSessionSingleFile)$' \
  -benchmem -benchtime=3x -count=3
```

| Median allocations per operation | v0.7.0 | Candidate |
|---|---:|---:|
| Selected checks cold | 18,561 | 18,574 |
| Selected checks warm | 18,355 | 18,353 |
| Single-file edit, fresh load | 15,759 | 15,759 |
| Single-file edit, persistent session | 3,768 | 3,768 |

The session reused 23 packages per operation. The short benchmark and
shared machine do not support a latency guarantee. Runs used local builds
during development. Capture binary hashes with the runner for each replay.
