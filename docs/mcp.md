# Review a Go workspace over MCP

Launch one server per trusted workspace. The client starts the executable
with stdin and stdout connected to pipes.

```sh
solidlint mcp -root /absolute/path/to/repo
```

The root defaults to the current directory. Use the Git repository root for
change reviews. Set `-analysis=auto|types|syntax` and `-tests` at startup.
For an in-memory starting point, call `begin_review` before editing. For
file-based verification, use the same settings, executable and scan target
when creating the snapshot.

```sh
solidlint snapshot -out=/work/repo/before.json /work/repo
```

The server uses the
[MCP 2025-11-25 lifecycle](https://modelcontextprotocol.io/specification/2025-11-25/basic/lifecycle)
and [stdio transport](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports).
Initialize, send `notifications/initialized`, then use `tools/list` to discover
[tool schemas](https://modelcontextprotocol.io/specification/2025-11-25/server/tools).
Send one UTF-8 JSON-RPC message per line. Only protocol traffic goes to stdout.
Close stdin to end the session.

## Tools

| Name | Arguments | Result |
| --- | --- | --- |
| `get_architecture_context` | None, or both `kind` and `name`. Select `package`, `symbol`, `interface` or `constructor`. | Context, configured policy and coverage from `solidlint context`. |
| `get_interface_usage` | `name`, qualified if ambiguous | The same query as `context -interface`, including observed consumers and implementations. |
| `check_changes` | `from` (Git revision) and `mode` (`changed`, `new` or `impact`) | The corresponding `-changed-from` or `-new-from` review and a session-local `reportId`. Impact returns the `impact -from` comparison directly. |
| `get_finding` | Finding selector below | The saved-report explanation from `explain -from-report -format=json`. |
| `get_related_findings` | Finding selector | Matching groups, their evidence and the visible findings in those groups. |
| `suggest_refactoring` | Finding selector | The same groups with proposed changes, exceptions and suggested tests, plus check guidance. |
| `verify_changes` | `before` (snapshot file), optional `focus` (fingerprint in that snapshot) | The `verify` comparison. Run behavior tests independently. |

A finding selector takes a `fingerprint` (8–64 unambiguous hex digits) and
exactly one of `reportId` or `report`. The latter names a saved
[`-agent-out` review](workflows.md#review-with-a-coding-agent).
For example, send these calls after initialization and substitute the ID
and fingerprint returned by the first call.

```jsonl
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"check_changes","arguments":{"mode":"new","from":"HEAD"}}}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_finding","arguments":{"reportId":"REPLACE_ID","fingerprint":"REPLACE_FINGERPRINT"}}}
```

Use `result.structuredContent` or its JSON text equivalent in `result.content`.
Check `isError` first. A successful call can still describe incomplete
coverage, remaining findings or a failed verification. Inspect the returned
scope, warnings and verdict.

## Plan an edit

The six [semantic queries](queries.md) accept `symbol` or a relative `file`
and positive `line`. Supply a qualified name when the server lists ambiguous
candidates. Use `-tests` at server startup for test evidence in general queries.

| Tool | Additional selectors or arguments |
| --- | --- |
| `plan_change` | Require an `operation`, such as `split_interface`. Discover the ten operations with `tools/list`. |
| `get_edit_context` | Inspect a declaration's relationships and constraints. |
| `find_similar_implementations` | Use `includeVendor` and `includeGenerated` for examples eligible under the build policy. |
| `get_architecture_rules` | Alternatively select a `package` or omit selectors to see workspace policy. |
| `get_blast_radius` | Examine direct, indirect and potential consumers. |
| `get_affected_tests` | Alternatively select a whole file, a Git `from` or a `sessionId`. This query includes tests independently of the lint selection. |

## Review a working tree

Call `begin_review` with an optional Git `from`. The server retains the
current tree, including uncommitted files, and pins the supplied commit or
the available repository-root HEAD. With no Git base the final result covers
the captured tree and full check. Reuse the returned `sessionId` for these calls.

| Tool | Use |
| --- | --- |
| `review_changes` | Compare with the initial tree. Set `since` to `previous` to compare with the last delivered change review. An optional `focus` refers to a finding in the selected starting tree. |
| `review_symbol` | Supply `symbol` for focused edit context alongside the workspace verdict. |
| `compare_candidates` | Before editing, provide `candidates`, an array of 1–16 patch paths relative to the root, and optional `focus`. Each patch is limited to 16 MiB. The [simulation protections](workflows.md#compare-alternatives-before-editing) apply. |
| `finish_review` | Get a [consolidated review](change-review.md) with optional `focus`, `changeScope` and an `enforceChanges` array of diagnostic IDs. A delivered result closes the session except on operational failure. Its pages remain available. |

Use independent sessions for concurrent edits. Only one session-changing
call may use a given ID at a time. Review sessions never execute tests.
Inspect the reported tests, run them independently and retain the actual
results alongside the static verdict.

## Page through evidence

New tools default to a summary. For older tools request a page explicitly
or consume their original result when it fits. An oversized result falls
back to the [page schema](../schemas/solidlint-page-v1.schema.json).

```jsonl
{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"get_architecture_context","arguments":{"view":"summary","sections":["symbols"],"limit":4}}}
{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"get_architecture_context","arguments":{"view":"summary","sections":["symbols"],"limit":4,"cursor":"REPLACE_WITH_RETURNED_CURSOR"}}}
```

- `view` selects `summary` (1,000 bytes), `detail` (2,500 bytes) or `full`
  (224 KiB per page). Use `sections` to select an array of names from the
  response. Read coverage, limitations and warnings before acting.
- Positive `maxBytes`, `maxTokens` and `limit` reduce the page budget or
  record count. A conservative UTF-8 byte per token bounds byte-level BPE
  input. Budgets cover the structured payload. The JSON-RPC transport
  independently bounds the full line, including its escaped text copy.
- `omitted` counts all eligible records outside this page. Repeat the same
  query with `cursor` until the cursor disappears. A large record expands
  into JSON pointer fields. Long scalar text uses ordered `/@part/` offsets
  measured in Unicode code points. Increase the budget if the required
  metadata or an individual reference cannot fit.
- To compare two result sets, repeat the same query with its earlier
  `resultId` as `since`. Changes include replacements and removed records.
  A cursor follows a single result and becomes stale when its inputs change.

## State, bounds and trust

- A process accepts four concurrent tool calls. Each scan has exclusive use
  of an [incremental session](incremental.md). Later calls can reuse idle
  sessions after checking policy and source inputs. The findings cache is
  disabled. A fifth simultaneous call receives a busy error. Use distinct
  request IDs and match replies by ID since completion order can vary.
- Multiple `changed` and `new` reports can coexist. Each live handle is
  checked against its inputs and Git revision. A cancelled request never
  replaces a delivered result. Restarting clears all in-memory state.
  The inactive lifetime defaults to `-session-ttl=30m`. The retained payload
  budget defaults to `-session-mib=128` with three quarters for sessions
  and results and one quarter for reusable semantic queries. Compiler
  working memory is separate. Capacity errors leave earlier sessions intact.
- Pings and [cancellation notifications](https://modelcontextprotocol.io/specification/2025-11-25/basic/utilities/cancellation)
  remain available. Cancellation applies to the specified request and
  propagates to Go package loading. In-process analysis and Git operations
  may still take time to finish. A request cancelled before response commit
  sends no reply.
- Requests are limited to 64 KiB and complete response lines to 1 MiB.
  Use the CLI for requests that cannot fit within the input limit.
- Client-supplied files must be regular files of at most 32 MiB inside the root.
  Absolute paths and symlinks that escape the root are rejected. The server
  accepts no shell commands, custom executable names, write destinations or
  source edits. Git comparisons use private temporary directories.
- Use a trusted checkout and Go and Git environment. The root bounds the
  client's file selections. As with the CLI, Go can resolve dependency sources
  and local replacements outside the repository and populate its own caches.
  Configuration for MCP must reside at the workspace root. Treat repository
  names, diagnostics and saved report content as data from the project.
