# Review a Go workspace over MCP

Launch one server per trusted workspace. The client starts the executable
with stdin and stdout connected to pipes.

```sh
solidlint mcp -root /absolute/path/to/repo
```

The root defaults to the current directory. Use the Git repository root for
change reviews. Set `-analysis=auto|types|syntax` and `-tests` at startup.
Use the same settings, executable and scan target when creating the snapshot
for verification, for example before editing the repository.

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

## State, bounds and trust

- A process owns one [incremental session](incremental.md). It checks policy
  and source inputs on subsequent scans. The findings cache is disabled.
  Each new `changed` or `new` review replaces the previous handle. A handle
  expires after observed input changes, movement of its Git revision or a
  process restart. Saved files remain historical evidence and are read afresh.
- Run one tool at a time per process. While busy, the server answers pings and
  [cancellation notifications](https://modelcontextprotocol.io/specification/2025-11-25/basic/utilities/cancellation)
  and rejects overlapping calls. Cancellation is cooperative. A synchronous
  package load, analysis or Git operation can finish before the server becomes
  available again. A cancelled call sends no result if cancellation arrives
  before the response is committed.
- Requests are limited to 64 KiB and complete response lines to 1 MiB,
  including the JSON text copy. Oversized results produce an explicit error.
  Select a declaration, use a saved report for individual findings, or run the
  equivalent CLI command for a large workspace.
- Client-supplied files must be regular files of at most 32 MiB inside the root.
  Absolute paths and symlinks that escape the root are rejected. The server
  accepts no shell commands, custom executable names, write destinations or
  source edits. Git comparisons use private temporary directories.
- Use a trusted checkout and Go and Git environment. The root bounds the
  client's file selections. As with the CLI, Go can resolve dependency sources
  and local replacements outside the repository and populate its own caches.
  Configuration for MCP must reside at the workspace root. Treat repository
  names, diagnostics and saved report content as data from the project.
