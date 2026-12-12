# Incremental analysis in watch and LSP

Use `solidlint watch -interval=2s -fail=false ./...` for a continuous terminal
report or `solidlint lsp` for editor diagnostics on saved Go files. Each watch
process keeps one workspace session. The language server keeps a separate
session for each workspace root. Restarting the process discards these
sessions. One-shot checks continue to load the workspace from disk.

## What an edit changes

The initial scan loads the selected packages through `go/packages`. Later
scans fingerprint Go source bytes and check module inputs. For an edit that
keeps the package, imports and build inputs stable, the session reparses the
edited file. A typed scan checks its package and all direct and transitive
importers again. Unaffected packages keep their syntax and type information.
Syntax scans skip type checking.

For example, if `service` imports `adapter` and `adapter` imports `contract`,
editing a method on `contract.Port` updates type information in all three
packages. An edit confined to `service` can reuse the types in both of its
dependencies. A separate package with no dependency on these three keeps its
existing types in either case.

Each scan starts with unfiltered package records. It applies the current
exclusions, generated-file policy and suppressions, and runs the normal plan
over the complete selected workspace. Program checks can still report a
finding in an unchanged file. The result cache is independent of workspace
reuse. `-cache=false` disables the on-disk findings cache. `-timings` includes
session refresh work in the package loading stage.

## When a scan reloads

A fresh load lets Go resolve new, deleted or renamed files, changed imports,
package declarations, build directives and module boundaries. Changes to
analysis policy, scan targets or the build environment also invalidate reuse.
The session tracks local replacements and modules listed by `go.work`. An edit
in a dependency outside the selected packages triggers a fresh load. Watch
polls file contents as well as sizes and modification times, including local
module sources and explicit configuration and baseline files.

The loader takes the conservative path for test variants, unsupported build
overlays, untracked compiled files, incomplete local import graphs and
workspaces whose inputs it cannot establish. A parse or type failure during
refresh goes through the normal loader. This preserves strict errors in
`-analysis=types` and package warnings and fallback in `-analysis=auto`.
A later successful scan can start a new session.

## Measuring a single-file edit

From the repository root, run the focused parity tests and benchmark.

```sh
go test ./internal/analyzer -run '^TestWorkspaceSession'
go test ./internal/analyzer -run '^$' -bench '^BenchmarkWorkspaceSessionSingleFile$' -benchtime=5x
```

By default the benchmark uses a temporary module with 24 packages. To measure
an existing project, set `SOLIDLINT_BENCH_MODULE` to an absolute path to a
disposable, buildable module copy. Preserve any relative replacement modules
and workspace layout. The benchmark creates a temporary Go file in a package
that no other selected package imports, changes a function body on each
iteration and removes the file at the end. It leaves existing source intact.

Both variants use the stable profile, strict types and a warmed findings
cache. Each iteration writes the edit, loads all selected packages, validates
suppressions and runs the plan. The `fresh` variant loads through
`go/packages` each time. The `session` variant retains the workspace between
iterations. Compare `ns/op` and `reused-pkgs/op`. After timing, each variant
compares its last findings against a fresh uncached scan. These measurements
exclude process startup, polling delay, editor transport and report rendering.
An edit to a widely used interface can cost more because its importers also
need fresh types.

### Local measurements

A development run on an Apple M1 Max with Go 1.26.11 and `GOMAXPROCS=5`
used three timed edits per variant on disposable archives of
[the reviewed modules](evaluations/consumer-review.md). The table gives
mean seconds per operation with normal Go cache access.

| Module | Reload every edit | Reuse session | Reused packages |
|---|---:|---:|---:|
| TraceCanvas server | 1.127 s | 0.069 s | 13 of 14 |
| Tunnel server | 9.612 s | 2.911 s | 212 of 213 |

The final result for each variant matched the uncached scan. These are
leaf-edit measurements. They do not predict cold startup times or the cost
of a change to a widely used interface. Concurrent builds and cache access
affected timings. In two earlier sandboxed runs with ten Go workers,
TraceCanvas reloads took 5.36–14.29 s and session edits took 0.33–0.35 s.
Tunnel reloads took 22.71–40.66 s and session edits took 5.41–6.57 s.
