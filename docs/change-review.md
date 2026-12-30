# Reviewing a Go change

Capture the starting tree before editing. A snapshot can include uncommitted
work. The Git base describes an independent point in the repository history.

```sh
reports=$(mktemp -d)
solidlint snapshot -extended -out="$reports/start.json" ./...
# Edit the implementation and its tests.
solidlint review -before="$reports/start.json" -from=HEAD -format=json ./...
go test ./...
```

Use either comparison or both. `-before` runs the same comparison as
`verify`, with optional `-focus=<unique fingerprint prefix>`. `-from` runs
`impact` against the resolved commit, including Git relocation hints. The
full `check` always runs over the requested selection. All requested stages
share one current analysis. A clean diff can still fail the full check because
of existing findings. A missing snapshot leaves the Git comparison available,
and a missing revision leaves the snapshot comparison available.

Read each stage's `exitCode` and result or error. The overall exit is the
highest stage code, raised to at least 1 for an explicitly enforced diagnostic.

| Code | Meaning |
| --- | --- |
| 0 | All requested stages passed. Review any advisory evidence. |
| 1 | Check threshold reached, comparison needs review or regressed, or an enforced diagnostic matched. |
| 2 | Input or operational error. Consult each completed stage for usable evidence. |

`-fail=false` disables the ordinary severity threshold for the full check.
It leaves verification, impact, strict baseline processing and explicit
enforcement active. Use matching analysis and policy flags when capturing and
reviewing. A changed policy can itself require review. Strict expired or stale
baseline entries give a check failure (1) and prevent snapshot comparisons
(2). The behavior field stays `untested`. Run the project's tests separately.

## Choosing what to examine

`snapshot` still writes v1 by default. Opt into v2 with `-extended` to store
qualified routine names, SHA-256 digests of formatted bodies and complexity
counts. No routine source is embedded. Both versions work with `verify`,
`review` and `simulate`. A v1 starting snapshot leaves body and complexity
comparisons unavailable. Git review captures both sides with extended evidence.

[Change diagnostics](change-diagnostics.md) are advisory by default.
Only declare `-change-scope=internal` or `-change-scope=api-preserving` if
the change must preserve the exported surface. To make an individual signal
require review, repeat `-enforce-change` with its ID.

```sh
solidlint review -before="$reports/start.json" -change-scope=api-preserving \
  -enforce-change=unnecessary-api-change -enforce-change=dependency-leak ./...
```

For visible findings with grouped evidence, alternatives rank a local
caller-compatible option first and a coordinated migration second. Review
the affected methods, field access, dependencies, API constraints, tests and
legitimate exception before choosing a change. Missing evidence is a reason
to inspect the implementation. The tool does not apply either suggestion.

## Comparing candidate patches

Start from the unchanged tree used to capture the snapshot. Each candidate
is a separate unified diff against that same input.

```sh
solidlint simulate -ranked -before="$reports/start.json" \
  -candidate=local.patch -candidate=migration.patch -format=json ./...
```

With `-ranked`, use `-focus` to require resolution of one starting finding.
The v2 document preserves each candidate's verification result or error.
A passing candidate precedes a review, regression or invalid patch. Within a
verdict a candidate outranks another when it is at least as good on every
measured dimension and better on one. Evidence covers new findings, hidden or
possibly moved findings, risk paths, remaining groups, target resolution, API
removals and additions, dependency changes and touched files. Rank is one
plus the number of dominating candidates. Ties and conflicting trade-offs can
leave several leaders. Only a unique passing leader in a comparison of multiple
candidates can receive a recommendation. Review or error exits from the other
candidates remain visible and affect the command exit.

The [schemas](../schemas/README.md) describe all three opt-in formats.
