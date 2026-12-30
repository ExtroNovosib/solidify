# Change diagnostics

[Review a change](change-review.md) to compare a full snapshot or a Git
base with the current tree. Each diagnostic names its comparison, before and
after evidence, locations, confidence, a plausible exception, uncertainty and
a suggested correction. The IDs below belong to review. They are separate
from ordinary finding fingerprints, rule selection and suppression directives.

| ID | Evidence | What to check |
| --- | --- | --- |
| `introduced-fake-abstraction` | A new interface replaces a concrete dependency, mirrors its method set and has that sole observed implementation. | A test seam or plugin boundary can justify one implementation. Check the operations the consumer needs. |
| `responsibility-relocation` | A unique nontrivial body retains its operation name and signature while changing package or receiver. For a method, the original owner still exists. | A phased migration may preserve the body. Check ownership, invariants and shared writes. |
| `dependency-leak` | An existing declaration replaces an interface dependency with a selected concrete type that has methods. | Inspect composition roots and intentional adapters before restoring a narrow port. |
| `contract-weakening` | A retained interface loses an operation or a new observed path reaches a stub. | Verify intended migrations and run operation-specific contract tests. |
| `unnecessary-api-change` | The declared API-preserving scope conflicts with a changed, added or removed exported declaration. | Check external consumers and approved migrations. Requires an explicit scope. |
| `complexity-redistribution` | A caller loses branches while new helpers reached through resolved direct calls restore or exceed the original branch count. | Named helpers can improve readability. Review duplicated decisions and cohesion. |
| `suppression-regression` | A finding becomes suppressed, excluded or baselined, or a hidden disposition changes. A low-confidence signal also covers an absent finding on unchanged source when its check was deselected or a threshold crossed its prior measurement. | Check the reason, scope and expiration. A file-only location points at the start of the file. |

For a possible policy effect, review the same tree with the previous policy.
Edits in another file can resolve a finding even when its primary source is
unchanged. A threshold change unrelated to the finding or a change to the
primary source does not trigger this inference.

Body matching and branch counts require extended evidence. Branch redistribution
also requires current typed call edges. Contract, boundary
and API checks require complete type coverage. The observed selection can omit
external implementations and callers. Review limitations alongside findings.
A missing diagnostic cannot establish behavioral equivalence.
