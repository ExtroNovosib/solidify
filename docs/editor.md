# Use solidlint in an editor

Start `solidlint lsp` as a second Go language server alongside `gopls`.
The editor launches it and exchanges Language Server Protocol messages over
standard input and output. Install the CLI and put both `solidlint` and `go`
on the editor's `PATH`. Open a trusted Go module folder as your workspace.
Like `solidlint check`, the server may run Go tools to load packages.

## Neovim

For Neovim 0.11 or later, put this in your Lua configuration and reopen a Go
file in a project with a `go.mod` file.

```lua
vim.lsp.config('solidlint', {
  cmd = { 'solidlint', 'lsp' },
  filetypes = { 'go' },
  root_markers = { 'go.mod' },
})
vim.lsp.enable('solidlint')
```

Use `:checkhealth vim.lsp` to check attachment. In any editor that supports
custom language servers, choose the executable `solidlint`, argument `lsp`,
language `go`, and stdio transport. Use an editor that supports versioned
`WorkspaceEdit.documentChanges` for suppression actions.

## Inspect a finding

- Open or save a Go file. The server scans the workspace folder and refreshes
  diagnostics for its open, saved Go files. Editing clears the current file's
  diagnostics until the next save. Closing it clears them as well.
- Hover over a diagnostic for its check ID, affected symbol, evidence,
  remediation advice, and an example of a legitimate exception. In Neovim
  use `:lua vim.lsp.buf.hover()`.
- Follow related locations from the diagnostic or use Go to Definition
  on the finding to visit the related sites reported by the check. For
  example, a repeated type switch can link to another switch in the module.
  Other servers such as `gopls` may also return definitions.
- Search workspace symbols to jump to affected declarations, including
  findings in unopened files from the last scan. In Neovim try
  `:lua vim.lsp.buf.workspace_symbol('Service')`.
- Diagnostics include the original check ID as `code` and the fingerprint,
  subject, and evidence in `data`. Pass the fingerprint to
  `solidlint explain <fingerprint> ./...` with the same analysis flags.

## Suppress a reviewed exception

Write a short explanation immediately above the line where the diagnostic
starts. Save the file. The marker alone does not suppress anything.

```go
//solidlint:reason The upstream RPC contract requires these methods together
type LegacyPort interface {
    // ...
}
```

Place the cursor on the finding and choose the **Suppress** quick fix
(`:lua vim.lsp.buf.code_action()` in Neovim). For a fat interface the
proposed replacement is

```go
//solidlint:ignore SOLID-I/fat-interface The upstream RPC contract requires these methods together
```

Review the change and save to rerun analysis. The server returns a
versioned edit to the client and never writes the source. It only changes
the marker. It offers no action without a specific explanation of at
least two words, for a stale or unsaved document, or when another finding
of that check shares the declaration, including a baselined finding. Avoid placeholders such as
`TODO`. A check-specific directive can cover the entire declaration header,
including future findings there. See the [suppression rules](../README.md#configuration-suppressions-and-baselines).

## Workspace and analysis options

Each local workspace folder supplied at initialization has its own analysis
session. For nested folders the closest folder owns the document. Without
workspace folders the server uses `rootUri`, then `rootPath`, then its
working directory. Restart the server after changing workspace folders.
Choose a folder for which `solidlint check ./...` works. Use separate folders
for independent modules with different policies.

The server discovers configuration from the workspace root on each scan,
including exclusions, thresholds and severity overrides. To opt in to
experimental checks or a reviewed baseline, add arguments to the launch
command, for example

```sh
solidlint lsp -profile=all -tests -baseline=.solidlint-baseline.json
```

Supported flags include `-analysis`, `-profile`, `-rules`, `-enable-checks`,
`-tests`, `-config`, `-threshold`, the dedicated threshold flags,
`-baseline`, `-baseline-stale`, `-baseline-expired`, `-cache`, and `-cache-dir`.
Relative flag paths resolve from each workspace folder. Baselines are read
only when requested. To pick up changes to configuration, dependencies or a
baseline, save a Go file. Analysis errors clear outdated diagnostics.
Check the editor's language server log and stderr for warnings or errors.
