# Architecture checks in the stable CLI

Version v1.0.0 promotes `SOLID-D/layer-import` and
`SOLID-D/interface-contract`. Both enforce policies supplied by the project.
The [upgrade guide](../architecture.md#upgrading-from-v080) describes the
effect on existing configurations. The [stable manifest](stable-v0.2.md)
records the positive and boundary fixtures in revision `stable-v0.2-r3`.

## Independent source sample

The [first review](agent-followup.md#architecture-graduation-evidence)
covered chi and go-cmp. For this follow-up, I reviewed three additional
public modules in the local Go module cache. Before inspecting their
diagnostics I listed the imports and interface declarations in each root
package, expanded embedded method sets, and recorded which entries the
test policies would forbid. The sample includes a flag parser, a logging
API and a WebSocket implementation.

The scope is every non-test, non-generated file in the root package
selected by Go 1.26.12 on macOS arm64. The CLI scanned each module
recursively from `.`. Policies name only the exact root package. Coverage
below counts all loaded packages with complete types in both auto and
types modes. The import counts measure unique direct paths per root,
so one dependency in four files counts once.

| Module | Git revision from module metadata | Typed packages | Root files | Imports | Interfaces | Method memberships |
|---|---|---:|---:|---:|---:|---:|
| github.com/spf13/pflag v1.0.10 | `0491e5702ad2bb108bc519a5221bcc0f52aa9564` | 1/1 | 42 | 16 | 4 | 13 |
| github.com/go-logr/logr v1.4.4 | `96a9abaa56526dd5d51745e817732a2d61505fb7` | 9/9 | 7 | 5 | 6 | 19 |
| github.com/gorilla/websocket v1.5.3 | `ce903f6d1d961af3a8602f2842c8b1c3fca58c4d` | 5/5 | 12 | 25 | 1 | 2 |

## Policies and reproduction

Use the stable profile with no explicit enables. Create one layer named
`public` containing just the module import path. In the strict run forbid
`os/exec`, `os`, `net/http` and `log/slog`. The control forbids only
`os/exec`. For each interface below, use that same module path as owner
and list all methods for the control. Remove just the entry in the last
column for the strict run. A dash means leave the list intact.

| Root | Interface | Full method list | Omit |
|---|---|---|---|
| pflag | boolFlag | IsBoolFlag, Set, String, Type | Type |
| pflag | Value | Set, String, Type | Type |
| pflag | SliceValue | Append, GetSlice, Replace | Replace |
| pflag | goBoolFlag | IsBoolFlag, Set, String | String |
| logr | LogSink | Init, Enabled, Info, Error, WithValues, WithName | WithName |
| logr | SlogSink | Init, Enabled, Info, Error, WithValues, WithName, Handle, WithAttrs, WithGroup | WithName |
| logr | CallDepthLogSink | WithCallDepth | — |
| logr | CallStackHelperLogSink | GetCallStackHelper | — |
| logr | Marshaler | MarshalLog | — |
| logr | Underlier | GetUnderlying | — |
| websocket | BufferPool | Get, Put | Put |
| websocket | proxy_Dialer (generated) | Dial | — |

Run the following from each module root with absolute paths for the CLI,
policy files and output directory. Keep reports outside the module.

```sh
for policy in strict control; do
  for mode in types auto syntax; do
    "$cli" check -profile=stable -analysis="$mode" -cache=false \
      -config="$policies/$policy.yml" -stats-out="$out/$policy-$mode.stats" \
      -format=json -fail=false . > "$out/$policy-$mode.json"
  done
  "$cli" policy -profile=stable -analysis=types -cache=false \
    -config="$policies/$policy.yml" -format=json . > "$out/$policy-status.json"
done
```

## Findings and adjudication

All 18 scans matched the preselected cases. The following table covers
the two graduated IDs. Other stable findings were outside the review.

| Module | Forbidden direct import | Unauthorized methods on declarations |
|---|---|---|
| pflag | `os` in flag.go:120 | Type on boolFlag at bool.go:7 and Value at flag.go:210, Replace on SliceValue at flag.go:219, String on goBoolFlag at golangflag.go:34 |
| logr | `log/slog` in context_slog.go:24 | WithName on LogSink at logr.go:426 and SlogSink at slogr.go:93 |
| websocket | `net/http` in client.go:16 | Put on BufferPool at conn.go:229 |

| Strict typed results | Expected | Found | Incorrect reports | Misses | Control findings |
|---|---:|---:|---:|---:|---:|
| Imports | 3 | 3 | 0 | 0 | 0 |
| Unauthorized methods | 7 | 7 | 0 | 0 | 0 |

The ten strict findings describe intentional designs under deliberately
restrictive review policies. A WebSocket handshake needs HTTP, logging
sinks preserve names and flag values expose their types. No project
change was judged actionable. There were no unresolved handwritten cases.
The review tests policy conformance and cannot estimate how frequently
maintainers choose a useful policy.

To check for missed methods, I traced `Type` through the local `Value`
embedding, `String` through the imported `flag.Value`, and `WithName`
through `LogSink`. Each appeared on the interface named by its contract.
To check for spurious imports, I reviewed repeated imports of `log/slog`
and `net/http`, the allowed `net/http/httptrace` subpackage, and the
generated-only `os` import in x_net_proxy.go. There were no duplicate
findings or findings for the subpackage or generated import.

The generated `proxy_Dialer` was unverified in both policies. Websocket
therefore had partial contract coverage despite complete package types.
Syntax mode reported all three prohibited imports and left contract
coverage unavailable. Across modes, every comparable finding retained
its location, evidence and fingerprint. Replaying all scans with the
pre-graduation build and explicit enables produced identical JSON after
accounting for the two changed maturity values.

## Additional regression cases

Two hand-written import cases exposed defects outside the module sample.
The logic-package check incorrectly reported a raw-string import of
`net/http` used only for a status code. It also missed an HTTP client
when the same file used a second alias for status codes. Syntax mode
could miss the dependency entirely when only the logic and implementation
lists were configured. `TestStableLayerHTTPImportSpellings` exercises both
cases in all three modes. The corrected check reports only the client.
