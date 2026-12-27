# Agent workflow follow-up

The reference is v0.8.0 (`a39d88f`). The original triage and allocation
trials used Go 1.26.12 on macOS arm64. The [controlled timing
comparison](#controlled-linux-timing-comparison) used the same Go version
on Linux arm64 after the two architecture checks joined the stable profile.
The [original evaluation](agent-v1.md) used different development binaries.

## Matched triage

Two fresh agents used the same model (GPT-6.3 Astra), medium reasoning,
a three-minute limit, the same prompt and one batch of file reads. Each
reviewed chi and go-cmp. The only input differences were the build's
preview and the directory letter. The task was to report visible findings,
incomplete type coverage, the first ID and location, then identify a risk,
a reason to defer change and a behavior test. Each read the preview and
the first row's full offline explanation. Both completed in one batch
without retries. Neither edited source or ran the suggested tests.

| Project | Visible / incomplete | First observation | Both agents' conclusions |
|---|---|---|---|
| chi | 2 / 0 | `SOLID-I/fat-interface` at `chi.go:66:6` | Router has 25 methods. Check real consumers before splitting an intentional facade. Exercise each needed operation on the wired Mux. |
| go-cmp | 5 / 0 | `SOLID-O/type-dispatch` at `cmp/compare.go:197:2` | Two dispatch sites may diverge. A closed set can justify explicit switches. Test each site's semantics for all shared variants and the default case. |

| Agent input | v0.8.0 bytes | Candidate bytes | v0.8.0 tokens | Candidate tokens |
|---|---:|---:|---:|---:|
| chi preview | 954 | 357 | 256 | 116 |
| chi explanation | 1,694 | 1,694 | 441 | 441 |
| go-cmp preview | 3,013 | 613 | 751 | 192 |
| go-cmp explanation | 2,728 | 2,728 | 736 | 736 |
| Total | 8,389 | 5,392 | 2,184 | 1,485 |

The saved reports were outside the working trees. Token counts are exact
for these UTF-8 files using tiktoken 0.14.0 and `o200k_base`, counting
each file separately. Preview tokens fell 69% and the combined input fell
32%. These figures exclude tool framing, system instructions, reasoning,
outputs and other session costs. The provider did not report billable
session totals. Two read-only tasks cannot establish general fix quality
or a reduction in end-to-end agent time. Requiring a lookup for every row
could outweigh the savings. Select `-agent-detail=message` for broad triage.

### Compatibility after rule graduation

A second CLI replay used the shorter relative report path `../review.json`
and the nine-check stable profile. With the same encoding, chi and go-cmp
previews together used 292 tokens compared with 981 in v0.8.0. Including
the first explanation for each project brought the totals to 1,469 and
2,158 tokens respectively. These are replayed inputs. The independent
agent trials above used the earlier development build.

The new CLI reproduced the offline explanations of all nine saved
v0.8.0 findings byte for byte. They comprised the two chi findings, five
go-cmp findings and two [architecture fixture](architecture.md) findings.
The old build used explicit enables for the latter. In a separate copy
of the positive fixture, a v0.8.0 baseline accepted both original findings.
Adding a disallowed `Delete` method still produced a new finding with exit 1.
Suppressing only the interface contract left the import violation visible.

## Architecture graduation evidence

Two modules were read from local Go module caches. The source revisions
came from the cached Git metadata. Tests and generated sources were excluded.

| Module | Git revision | Target | Complete packages in types and auto |
|---|---|---|---:|
| github.com/go-chi/chi/v5 v5.3.0 | `3b171578ca44dfd75ca3c5cbddc7b44c600a7b49` | module root | 2/2 |
| github.com/google/go-cmp v0.7.0 | `9b12f366a942ebc7254abc7f32ca05068b455fb7` | ./cmp | 10/10 |

Before running the checks, inspect non-test imports in the target's top
package for regexp and os/exec. Inspect the traversal interface Routes
in chi.go and reporterIface in cmp/options.go. For each module enable
`SOLID-D/layer-import` and `SOLID-D/interface-contract` alongside stable
checks. Use one named layer matching exactly that package. For example,
the strict chi policy was

```yaml
enabled_checks: [SOLID-D/layer-import, SOLID-D/interface-contract]
architecture:
  layers:
    public:
      packages: [github.com/go-chi/chi/v5]
      forbidden_imports: [regexp, os/exec]
  contracts:
    - owner: github.com/go-chi/chi/v5
      interface: Routes
      allowed_methods: [Routes, Middlewares, Match]
```

For go-cmp use owner and package `github.com/google/go-cmp/cmp`,
interface `reporterIface` and methods `PushStep`, `Report`. The control
policies allow regexp, retain the ban on os/exec and add `Find` or
`PopStep` respectively. Run each policy with `check -analysis=types
-cache=false -format=json -stats-out=stats.json -fail=false -config=policy.yml`
and the listed directory. Repeat in auto and syntax modes.

| Check | Expected and observed strict findings in types and auto | Paired controls |
|---|---|---|
| Layer import | regexp in chi tree.go:10 and cmp/options.go:10 | No findings |
| Interface contract | Find on Routes at chi.go:118 and PopStep on reporterIface at cmp/options.go:522 | No findings |

Syntax mode reported both imports and skipped the two typed contracts.
There were no missed or spurious reports in these four designated
observations or their controls. All four strict findings describe intentional
library designs under deliberately restrictive evaluation policies.
They provide no evidence that these projects should remove the methods
or dependencies. No other package was manually classified for misses.
These observations supported opt-in use. A subsequent [graduation review](architecture.md)
expanded the source sample, checked for misses and added both policy
cases to the stable verdict manifest. See the [upgrade notes](../architecture.md#upgrading-from-v080)
for the change in default selection after v0.8.0.

## Reproducing timing and output comparisons

Build the two binaries from separate source trees with the same toolchain.
Put the Go installation on PATH. The optional tokenizer needs tiktoken
and cached encoding data. The runner works without it when `--tokens`
is omitted. Run the following on an idle host, adjusting the load ceiling
for the machine.

```sh
GOMAXPROCS=2 python3 scripts/evaluate-agent-workflow.py \
  /path/to/old /path/to/new /path/to/go-cmp /path/to/chi \
  testdata/violations testdata/clean --repeats 10 --tokens --stages \
  --max-load 2 --max-slowdown 5 --max-preview-tokens 200 > comparison.json
```

The runner alternates order and uses separate cold caches, then warm
runs and one-line edits. It records binary hashes and samples one-minute
load before the first project and after each project. A host above the
selected limit fails qualification. If the limit is exceeded during the
run, the JSON retains completed measurements and records a `load_1m`
failure. A canonical mismatch or a median
slowdown above the selected percentage or a candidate preview above
the selected token budget produces a failing exit with JSON
measurements. The runner uses a shorter report path than the agent trials,
so preview byte and token counts differ slightly.

### Earlier macOS diagnostic results

A ten-pair run on the shared machine used the same command without
`--max-load`. The idle check with a limit of 2 declined to run. The
one-minute load during the diagnostic run ranged from 90.7 to 105.8 on
ten logical CPUs. These numbers cannot qualify idle-host latency.

| Sample | Preview tokens before → after | Cold median change | Warm | One-line edit |
|---|---:|---:|---:|---:|
| go-cmp | 738 → 179 | −11.88% | −29.11% | +7.83% |
| chi | 243 → 103 | +8.71% | −6.74% | −3.06% |
| Violations | 469 → 162 | −2.83% | −0.32% | +0.23% |
| Clean | 62 → 62 | +4.18% | +3.92% | +5.91% |

All four comparisons matched canonical typed JSON, default text and exit
codes. The 200-token preview budget passed. The timing check exited 1
with three medians above 5%. Median package loading and type analysis
rose from 200 to 232 ms on the go-cmp edit, 192 to 200 ms on chi cold
and 30 to 32 ms on the clean edit. The corresponding medians outside
that stage changed from 37 to 38 ms, 33 to 35 ms and 7.7 to 8.4 ms.

An earlier five-pair development run flagged go-cmp cold and warm, chi
after an edit and the violations fixture warm and after an edit. None
of those five crossed 5% in the ten-pair run. The observed variability
does not identify a reproducible regression. Keep the 5% investigation
threshold for a controlled replay.

The SHA-256 digests of the development binaries used for the ten pairs
were `3098c2022d352dc094b358b3d00e66c4e2f79a93ef7ef8eac838b30ec88271c7`
for v0.8.0 and
`750c669c1126050ea398a2240a09807dac77c93520bdce7468d218feafabcdbc`
for the candidate. A subsequent change made JSON decoding order explicit
in the simulation-only manifest reader.

## Stable analyzer and allocation comparison

The stable-profile microbenchmark loads the violations fixture once,
disables the findings cache and measures selection and analysis on the
loaded packages. On macOS arm64 with Go 1.26.12 and `GOMAXPROCS=2`,
ten pairs of 1,000 operations alternated which build ran first. Median
analysis took 225.330 µs for v0.8.0 and 225.135 µs for the candidate.
Median allocated bytes per operation increased 0.82%. This isolates the
analyzer from package loading and process startup.

| Median allocations per operation | v0.8.0 | Candidate |
|---|---:|---:|
| Loaded stable analysis | 1,746 | 1,753 |
| Selected ISP checks, cold | 18,568 | 18,565 |
| Selected ISP checks, warm | 18,351 | 18,352 |
| Single-file edit, fresh load | 15,756 | 15,762 |
| Single-file edit, persistent session | 3,768 | 3,771 |

For the other four rows each build ran five samples of three operations.
The persistent session reused 23 packages per operation. These small
macOS samples were used for allocation counts only. Wall time varied
by up to 31% with concurrent workloads.

To reproduce, copy the candidate's `internal/analyzer/run_bench_test.go`
into a temporary archive of v0.8.0. This adds the same measurement to
both builds. Compile each test binary once with `go test -c`, then run
from the corresponding `internal/analyzer` directory.

```sh
export GOMAXPROCS=2
"$binary" -test.run '^$' -test.bench '^BenchmarkRunStableLoaded$' \
  -test.benchmem -test.benchtime=1000x -test.count=1
"$binary" -test.run '^$' \
  -test.bench '^Benchmark(RunSelected(Cold|Warm)|WorkspaceSessionSingleFile)$' \
  -test.benchmem -test.benchtime=3x -test.count=5
```

## Controlled Linux timing comparison

I built the v0.8.0 archive and the candidate with the same Go 1.26.12
Linux arm64 toolchain using `go build -trimpath -buildvcs=false` on
`./cmd/solidlint`. The two binary SHA-256 digests were

| Build | SHA-256 |
|---|---|
| v0.8.0 | `d0191ea437f0097a302fb2a7d4202145dcf0ee22f7cd3d3c13da166c22592c31` |
| Candidate | `ab4db569d979cd7fccaeb479ad2f3b0f3f6896665e6f411aeebdda5ca0ac4b52` |

After the measurements, a fresh offline build from the v0.8.0 tag
and the final working tree reproduced both binaries byte for byte.

A run in the shared Linux VM stopped after chi when one-minute load
reached 2.64. I kept the load ceiling at 2 and moved the comparison to
a dedicated Linux 7.0.12 guest with four virtual CPUs, 3 GiB of RAM,
a read-only image, in-memory working directories and no network. The
guest ran only the benchmark. Its load readings cannot establish that
the physical macOS host was idle.

The inputs were go-cmp v0.7.0, chi v5.3.0, `testdata/violations` and
`testdata/clean`, in that order. Each boot began with the same Go build
cache. The runner used `GOMAXPROCS=2`, the 200-token ceiling with
`o200k_base` (tiktoken 0.14.0) and the 5% median slowdown threshold.
The [comparison command](#reproducing-timing-and-output-comparisons)
with `--repeats 50 --stages` records package loading and type analysis
alongside the wall time of each invocation.

### Runs with stage timings

The first boot flagged the violations fixture. I ran four additional
boots with the same image and arguments. These are all five results.

| Boot | Peak sampled load | Exit | Changes above 5% |
|---|---:|---:|---|
| 1 | 1.765 | 1 | Violations cold +6.65%, edit +5.88% |
| 2 | 1.597 | 1 | chi cold +9.88%, edit +6.22%. Violations warm +5.36% |
| 3 | 2.103 | 1 | go-cmp cold +8.33%, warm +5.71%. Stopped after violations on load |
| 4 | 1.806 | 1 | go-cmp warm +8.02%, chi edit +6.94% |
| 5 | 1.677 | 0 | None |

For each project and phase I pooled the raw durations from all four
complete boots, including those with timing failures. Each cell compares
the medians of 200 measurements per binary in milliseconds. Boot 3 was
incomplete and exceeded the load limit.

| Sample | Cold | Warm | One-line edit |
|---|---:|---:|---:|
| go-cmp | 76.78 → 76.76 (−0.03%) | 65.80 → 67.68 (+2.86%) | 69.78 → 69.15 (−0.90%) |
| chi | 98.29 → 100.36 (+2.10%) | 90.04 → 90.75 (+0.78%) | 90.94 → 93.65 (+2.98%) |
| Violations | 47.25 → 46.74 (−1.08%) | 42.08 → 40.87 (−2.89%) | 42.27 → 42.72 (+1.07%) |
| Clean | 14.39 → 14.18 (−1.49%) | 7.75 → 7.56 (−2.43%) | 7.97 → 7.83 (−1.77%) |

The largest pooled increase was on the chi edit. Its median loading and
type analysis rose from 84.79 to 88.08 ms. Subtracting that stage from
each wall time gave median remainders of 4.99 and 5.11 ms. Including
every available observation from boot 3 for diagnosis also left all
twelve median increases below 5%, with a maximum of 3.35% on the chi edit.

### Default CLI without timing instrumentation

I also ran each input on a fresh boot with the same binaries and limits,
omitting `--stages` so the measured scans used the ordinary CLI. For
each input, run the following command separately.

```sh
GOMAXPROCS=2 python3 scripts/evaluate-agent-workflow.py \
  /path/to/old /path/to/new "$sample" --repeats 100 --tokens \
  --max-load 2 --max-slowdown 5 --max-preview-tokens 200
```

In the first round, chi and both fixtures passed. Go-cmp exited 1 with
cold and warm medians up 5.89% and 9.43% respectively. The edit median
fell 0.61%. To check reproducibility I alternated two controls with two
more candidate runs on go-cmp. Each control compared two copies of the
v0.8.0 binary and omitted only the candidate preview limit because the
v0.8.0 preview already used 738 tokens.

| go-cmp run | Final load | Cold | Warm | Edit | Exit |
|---|---:|---:|---:|---:|---:|
| Candidate 1 | 1.206 | +5.89% | +9.43% | −0.61% | 1 |
| Control 1 | 0.746 | +0.07% | −0.01% | −0.71% | 0 |
| Candidate 2 | 1.657 | +2.74% | −2.29% | −2.75% | 0 |
| Control 2 | 1.453 | +4.87% | +2.00% | −0.19% | 0 |
| Candidate 3 | 2.165 | +6.59% | +2.43% | +1.56% | 1 |
| Replacement for over-limit run 3 | 1.970 | −5.66% | −0.21% | +1.18% | 0 |

Candidate 3 exceeded the load ceiling. I repeated that run with unchanged
limits. Pooling raw durations from all four runs, even the one over the
load ceiling, gave +0.93% cold, +3.53% warm and −2.16% after an edit.
The table below uses the three go-cmp runs within the load limit (300
pairs, including the first failure) and 100 pairs for each other sample.
Times are median milliseconds for v0.8.0 → candidate. The other guests
finished at loads of 1.535 for chi, 1.009 for violations and 0.400 for clean.
All guests started at 0.000.

| Sample | Preview tokens | Cold | Warm | One-line edit |
|---|---:|---:|---:|---:|
| go-cmp | 738 → 184 | 91.39 → 91.21 (−0.20%) | 78.08 → 80.61 (+3.24%) | 82.56 → 82.46 (−0.12%) |
| chi | 243 → 108 | 100.71 → 100.95 (+0.24%) | 90.53 → 94.28 (+4.14%) | 95.97 → 92.12 (−4.02%) |
| Violations | 469 → 167 | 47.53 → 46.81 (−1.51%) | 39.33 → 39.65 (+0.82%) | 42.08 → 41.23 (−2.02%) |
| Clean | 62 → 67 | 15.58 → 15.45 (−0.84%) | 8.45 → 8.44 (−0.14%) | 9.25 → 8.28 (−10.47%) |

All measured samples matched typed JSON, default text and exit codes.
Every candidate preview fit 200 tokens. The largest increase among the
default-path medians in the table was 4.14% on warm chi. The individual
timing failures did not persist in the pooled measurements. These results cover the
listed inputs and environment. They do not predict latency on a busy
host or on a project enforcing its own architecture policy.
