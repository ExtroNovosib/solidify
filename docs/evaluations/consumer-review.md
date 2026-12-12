# Production review of interface and design findings

## Scope and method

This is a source review of a sample, conducted by coding agents. It has no
maintainer adjudication. It cannot establish population precision, recall
or readiness to promote an experimental rule.

The samples came from disposable Git archives of TraceCanvas `9096eb2` and
Tunnel `ad87644c` with its local client `f3268ab`. The two modules contain
14 and 213 packages respectively. Both scans used Go 1.26.11 on macOS
arm64 and the in-development CLI after the verb-boundary change and before
the two dependency-flow corrections. Paths are relative to `apps/server`.

```sh
solidlint check -analysis=types -profile=all -cache=false -format=json -fail=false ./... > findings.json
```

The initial reports contained 15 findings for TraceCanvas and 517 for
Tunnel. The enabled checks reflect `all` and default policy. These counts
measure volume. The verdicts below measure sampled usefulness.

## Consumer roles

The reviewer classified 23 interface fields from source before reading
the diagnostic lists. This was a targeted sample of consumers with at
least three available methods. It included both narrow readers and full
consumers. The check emitted 140 findings in Tunnel and none in TraceCanvas.

| Project | Expected narrow roles detected | Complete roles left quiet | Borderline findings | Clear misses |
|---|---:|---:|---:|---:|
| Tunnel | 11 | 6 | 1 | 0 |
| TraceCanvas | 0 | 5 | 0 | 0 |

The 11 narrow roles included the two fields in each of
`internal/webhooknotify/application/query/list_rules.go` and
`list_notifications.go`, the two job queries in
`internal/webhookreplay/application/query/compare_events.go` and the
evaluation, creation, update and deletion commands in
`internal/webhooknotify/application/command`. The readers received
unrelated write methods. The commands only needed a subset of the store.

The quiet controls exercised mock commands, gateway transformation and
template handling in Tunnel, plus tools, network connections and session
registries in TraceCanvas. Method values and local aliases mattered.

The borderline case is Tunnel's `internal/webhooknotify/delivery_worker.go:60`.
The worker uses two queue methods. Its constructor supplies the other three
to a runner. A narrower stored field can make sense while the constructor
still needs the full dependency.

A separate probe found a plausible missed opportunity in
`internal/webhookinbox/service.go:87`. The service uses two of three methods,
including a method value. The numeric fallback starts at four methods.
Retaining that boundary protects other cohesive three-method interfaces.

## Other checks

For each remaining rule with any findings in a project, the reviewer took
the first finding sorted by file, line, column and fingerprint. One sample
per rule and project biases the review toward earlier file names. Rules
without any findings have no sampled verdict. The two tables use the rule
suffix after the SOLID family letter. All paths omit the leading `internal/`
unless they start with `cmd/`.

### TraceCanvas

| Rule | Location | Review |
|---|---|---|
| I/fat-interface | agentapi/server.go:19 | Intentional. One consumer uses all 11 methods. |
| O/concrete-parameter | localserver/events.go:64 | Intentional. The helper manages WebSocket-specific behavior. |
| O/discriminator-dispatch | schemasource/load.go:127 | Intentional. The external YAML node kinds form a closed set. |
| S/complex-function | project/session.go:255 | Actionable. Undo eligibility can be tested independently of recovery. |
| S/low-cohesion-type | schemagraph/graph.go:62 | Intentional. Complementary indexes describe one graph. |
| S/flag-argument | schemecombine/place.go:56 | Intentional. Two adjacent calls select opposite bounds. |

### Tunnel

| Rule | Location | Review |
|---|---|---|
| O/discriminator-dispatch | cmd/server/main.go:158 | Uncertain. The primary condition only checks production. Three related sites do branch across modes. |
| D/concrete-dependency | cmd/server/main_01_main.go:231 | Intentional. Startup code also needs a concrete field. |
| O/concrete-parameter | cmd/server/routes.go:106 | Intentional. A private helper binds methods from its enclosing router. |
| I/constructor-role | billing/chargeguard/controller.go:83 | Incorrect. The same parameter supplies two roles with disjoint method sets. |
| I/fat-interface | billing/store.go:108 | Uncertain. No concrete beneficiary of a split was established. |
| O/runtime-exhaustiveness | inspector/export/export.go:26 | Intentional. A parser must reject unsupported input. |
| I/unused-dependency | reservations/wiring/module.go:35 | Incorrect. The policy is forwarded at line 95 and consumed in application/create.go. |
| O/parallel-implementations | tunnel/adapter/postgres/inspector_events_store.go:144 | Intentional. The adapters check typed pointers and already share pagination. |
| S/high-fan-out-type | cmd/server/routes_deps.go:30 | Intentional. A composition root gathers dependencies. |
| S/low-cohesion-type | auth/session.go:88 | Intentional. The facade preserves a public API. |
| S/god-type | auth/session.go:102 | Actionable. Account caching, session lifecycle and HTTP responsibilities can be separated. |
| S/mixed-import-clusters | auth/session.go:102 | Actionable. Lookup and conversion form a distinct group. This overlaps the preceding finding. |
| S/complex-function | config/config.go:145 | Intentional. A sequence of guards validates a single configuration. |
| S/flag-argument | inspector/adapter/http/routes_export.go:162 | Intentional. The flag preserves a collection response shape. |
| S/large-type | plans/usage_meter.go:91 | Actionable. Reservation and enforcement can be separated from periodic flushing. |
| S/mixed-input-surface | server/webhook_gateway_init.go:290 | Intentional. The constructor wires commands and queries at startup. |
| S/transport-workflow | webhookworkflow/adapter/http/handler.go:153 | Actionable. The handler constructs objects, coordinates admission and orders writes. |

Keep intentional designs separate from incorrect evidence. When a rule
changes, rerun the same revisions, compare findings by semantic site, and
inspect both additions and removals. A reduction in volume alone cannot
show that the change improved the analyzer.

## Recheck after the two corrections

The constructor rule now withholds its single-field recommendation if a
parameter feeds more than one field. The unused-dependency check recognizes
a transfer into an imported struct field as an escape. The same typed,
uncached command produced these results on the same archives.

| Project | Initial | Added | Removed | Retained with identical diagnostics |
|---|---:|---:|---:|---:|
| TraceCanvas | 15 | 0 | 0 | 15 |
| Tunnel | 517 | 0 | 12 | 505 |

The seven removed constructor recommendations involved two billing stores,
a tunnel adapter using the same dependency for ingress and notification,
and four workers using multiple lease capabilities. The five removed
unused-dependency findings involved a plan policy forwarded to the reservation
application and four clocks forwarded to the work queue. The receiving code
reads those fields. This review supports the changes for these cases.
An imported receiver can still leave a forwarded dependency unused.
A package-scoped analyzer cannot generally prove what the receiver does.

The separate [pinned Tunnel calibration](../calibration/tunnel-server.md)
at `9666c0af` with client `075ce78` passed 81 expected positive sites and
52 negative controls across 28 families after these corrections. The
verifier matched cold, warm and cache-disabled findings and confirmed that
the target checkout stayed unchanged. Its other 121 source-evidence rows
provide context and do not count as additional passes.
