# Local MCP measurements for the v1.1–1.4 workflow

The comparison uses a disposable archive of `aa12ee2791b98a40a3eb67f86117e613763aa6d2`
for both binaries. The legacy build advertised seven tools and the development
candidate advertised 18. Both ran with the default auto analysis and tests
excluded on macOS 27.0.1 arm64 with Go 1.26.12. All eight packages had complete
type information in the scoped symbol responses. An earlier 332,369-byte
package response under Go 1.26.3 had incomplete types in all eight packages.
It is excluded from this comparison.

## Results

Architecture requests are single observations in order, starting with the
workspace root, then package `internal/cli`, then the fully qualified symbol
`github.com/ExtroNovosib/solidify/internal/cli.Run`. The two size errors count
only the error message. The candidate automatically returned first pages for
the oversized requests. A separate package query set `view=summary` and
`sections=["symbols"]` and followed every cursor. Its row sums the full walk.
The script rejects missing or duplicate symbol references and replies above
1 MiB. The fixture table gives median / nearest-rank p95 for each metric.

Candidate SHA-256 `0e6ea38b72865ea0df5dc361ec4a8f77fdb94f7ee075b050b88e039f58b4da08`.

| Build | Request | Result | ms | Text bytes | Tokens | Wire bytes |
|---|---|---|---:|---:|---:|---:|
| legacy | root | size error | 967.9 | 40 | 10 | 129 |
| legacy | package | size error | 262.0 | 40 | 10 | 129 |
| legacy | symbol | full | 217.6 | 16102 | 3977 | 33595 |
| candidate | root | 3 of 1471 | 1220.0 | 912 | 283 | 2023 |
| candidate | package | 3 of 616 | 77.5 | 873 | 263 | 1945 |
| candidate | symbol | full | 83.1 | 15985 | 3960 | 33357 |
| candidate | all symbol pages | 291 of 291 | 7390.2 | 88013 | 26505 | 195421 |

The 97 symbol pages peaked at 2118 wire bytes per reply. Peak RSS was 80.6 MiB for legacy and 136.8 MiB for the candidate.

| Fixture call | n | ms | Text bytes | Tokens | Wire bytes | Edit visible |
|---|---:|---:|---:|---:|---:|---:|
| cold | 20 | 241.1 / 318.9 | 691 / 691 | 194 / 198 | 1569 / 1569 | — |
| warm | 40 | 5.3 / 7.7 | 691 / 691 | 194 / 198 | 1569 / 1569 | — |
| begin | 20 | 175.9 / 221.8 | 974 / 974 | 272 / 277 | 2165 / 2165 | — |
| leaf | 20 | 51.9 / 84.1 | 794 / 794 | 239.5 / 243 | 1795 / 1795 | 20 |
| interface | 20 | 48.2 / 103.3 | 797 / 797 | 240 / 243 | 1801 / 1801 | 20 |

Peak RSS across fixture runs was 23.7 MiB.

The synthetic warm median and p95 were below 200 ms. Both edit variants
were below one second at median and p95. The preserved full response for
the legacy symbol request exceeded 2,500 tokens. Use the explicit detail
view or the newer edit-context tool to apply that budget. Exhaustive summary
paging traded a smaller peak response for 97 requests and 7.39 seconds.
Prefer section selection and a larger view when reading the entire list.

## Protocol and limits

Each of ten rounds creates two fresh modules and servers, alternating which
edit kind goes first. A shared `Reader` interface has 24 direct consumers
in separate packages. Each session queries `get_edit_context` for `Reader`
once on a fresh server (cold), repeats twice unchanged (warm), calls
`begin_review` once, then calls `review_changes` after each of two successive
writes against that same starting snapshot. The leaf variant adds a function
to one consumer. The interface variant adds a method to `Reader`. Each write
replaces the preceding variant with a distinct name. Edit visibility counts
how often that name appeared in the first summary page. This only tests the
presence of those edits. It cannot establish exhaustive diagnostics, correct
runtime behavior, or agent performance.

Timing covers request write through complete response read, excluding server
startup, initialization, tool discovery, file writes and client decoding.
OS and Go caches persist across trials. Warm timings do not establish which
internal caches hit. Samples within a session are correlated and the tail
estimates are sensitive to host load. RSS uses the server's `wait4` high-water
mark and does not sum concurrent child processes. The candidate architecture
session also did the full pagination walk. Text bytes and `o200k_base` tokens
count the first MCP text item once. Wire bytes include JSON-RPC, the structured
copy when present and the newline. Opaque handles can vary token counts.

## Analysis reuse

The [separate loader benchmark](../incremental.md#measuring-a-single-file-edit)
used five edits to a leaf in a 24-package module on the same host. Fresh
analysis took 184.34 ms per edit and reused zero packages. A retained session
took 7.50 ms and reused 23 packages per edit. Both passed the final uncached
parity comparison. These times exclude MCP, page rendering and client work.

`TestConsolidatedSingleCurrentAnalysis` also passed. It observed one cold
cache-enabled scan of the current selection and identical execution-group
statistics in the full check, snapshot comparison and Git comparison.
The isolated Git base runs separately with the findings cache disabled.

## Reproduce

Run from the repository root with the pinned commit, Go dependencies,
Python environment and tokenizer data already available locally. The script
uses a temporary directory, disables Go proxy downloads and writes JSON to
stdout. The second command renders that saved run without restarting MCP.

```sh
go build -o /tmp/solidlint-candidate ./cmd/solidlint
uv run --offline --no-project --with tiktoken==0.12.0 python scripts/measure-agent-review.py /tmp/solidlint-candidate > /tmp/agent-review.json
uv run --offline --no-project --with tiktoken==0.12.0 python scripts/measure-agent-review.py --tables /tmp/agent-review.json
```
