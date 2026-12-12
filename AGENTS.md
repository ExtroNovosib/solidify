# AGENTS.md

## Repository overview

- This repository contains `solidlint`, a Go 1.26 CLI and golangci-lint plugin for detecting explainable SOLID design smells.
- Treat findings as heuristics. Preserve stable rule IDs, severities, evidence, source locations, fingerprints, and existing text, JSON, and SARIF behavior unless the task explicitly changes them.
- Read `README.md` and the relevant implementation and tests before changing analyzer behavior.

## Working agreements

- Keep changes focused and consistent with the existing Go style; format modified Go files with `gofmt` or `go fmt`.
- Add or update focused tests alongside behavior changes. Prefer existing test helpers and table-driven patterns.
- Keep deliberate violations in `testdata/violations`, clean examples in `testdata/clean`, and analyzer fixtures under their existing testdata directories.
- When adding or changing a check, update its documentation under `docs/checks/` and preserve configuration, suppression, baseline, and syntax/types/auto analysis semantics.
- When changing JSON or SARIF output, update the corresponding schema and regression tests.
- Do not edit generated files or checked-in baselines unless the requested change requires regenerating them; mention regeneration in the handoff.
- Do not add production dependencies without confirmation.

## Validation

- During development, run the narrowest relevant `go test` command first.
- Run `go test ./...` for general Go changes. Use `go test -short ./...` for an offline loop; `-short` skips E2E tests that download golangci-lint.
- Run `make precision` when analyzer detection behavior changes.
- Run `make sarif-check schema-check` when JSON or SARIF output changes.
- Run `make check` before pushing or handing off substantial changes when the required local tools are available. Report any skipped or failing checks.

## Code review rules

- Flag changes that can make clean fixtures produce findings or expected violation fixtures lose findings.
- Flag diagnostics that lose portable repository-relative paths, stable fingerprints, or valid JSON/SARIF schema output.
- Flag analyzer changes that unintentionally diverge between syntax-only, types-required, and auto fallback modes.
- Flag suppressions, exclusions, baselines, or cache behavior that can silently hide new findings outside their documented scope. Suppression directives (`//solidlint:ignore`, `//solidlint:ignore-file`, and the `solidify:` spellings) must name a known check ID or rule family and a reason; family and file-level directives are intentionally broader, so review them like baseline entries.

<!-- setup-subagents:start -->

## Delegating work

When delegation is authorized, give each independent assignment a fresh child.
Send only the objective, scope, necessary paths or excerpts, constraints and
expected result. Omit parent chat history, unrelated decisions and full logs.
Reuse a child only to continue its own assignment. Honor explicit user choices
and pinned workflow profiles.

**Codex** — Use `fork_turns="none"` and explicitly select `model` and
`reasoning_effort` where allowed. Resolve roles against the launcher's advertised
models and efforts using the lowest eligible rank in `~/.agents/skills/models.txt`.
If the file is absent, use the fallback column. Report blocked overrides or
missing profiles. Never silently inherit the coordinator's settings.

| Assignment                       | Codex role      | Fallback model and effort |
| -------------------------------- | --------------- | ------------------------- |
| Known check                      | GATE_RUNNER     | gpt-6-luna low            |
| Focused lookup or research       | RESEARCH_FANOUT | gpt-6.3-astra high        |
| Scoped implementation            | DAILY           | gpt-6.1-terra high        |
| Complex implementation or design | STRONG          | gpt-6.3-astra xhigh       |
| Plan repair                      | PLAN_REPAIR     | gpt-6.3-astra xhigh       |
| Security fix                     | SECURITY_FIX    | gpt-6.3-astra high        |
| Evidence refresh                 | PROOF_REFRESH   | gpt-6.1-terra medium      |

**OpenCode** — Start a new child session using `check` for known checks,
`explore` for focused read-only lookups, `general` for scoped implementation
and `complex` for design, difficult debugging or multi-component changes.
Keep `explore` read-only.

**Orca workers** — Use the same short brief as the worker spec. Apply the
target runtime's model and effort only through supported, authorized flags.

<!-- setup-subagents:end -->
