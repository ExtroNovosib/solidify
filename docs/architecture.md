# Architecture policy

Inspect the rules for the packages you plan to edit. The command uses the same configuration discovery, flags, package selection and exclusions as a check. It reports policy information and returns success even when a contract is violated. Use `check` for enforcement.

```sh
solidlint policy -format=agent ./internal/orders
solidlint policy -profile=all -format=json ./...
solidlint check ./...
```

The report shows which packages match `logic_packages`, `implementation_packages` and `composition_roots`. ISP consumer checks use `isp.consumer_packages`, falling back to `architecture.logic_packages` and then all packages. Composition roots are exempt from these ISP consumer checks and import restrictions. Check coverage explains selection, missing configuration and type availability. Contract status describes the declaration before suppression or baseline filtering.

```yaml
architecture:
  logic_packages: [example.com/shop/internal/orders/**]
  implementation_packages: [example.com/shop/internal/db/**]
  composition_roots: [example.com/shop/cmd/**]
  layers:
    orders:
      packages: [example.com/shop/internal/orders/**]
      forbidden_imports: [database/sql]
      forbidden_layers: [storage]
    storage:
      packages: [example.com/shop/internal/db/**]
  contracts:
    - owner: example.com/shop/internal/orders
      interface: Reader
      allowed_methods: [Read]
```

The optional `layers` mapping assigns import paths to named layers. Package and forbidden import patterns use the existing import-path rules. An exact pattern matches one package, `*` stays inside one path component and a trailing `/**` includes the base package and its descendants. Layer names must be distinct. Each layer needs at least one package pattern. Separate layers cannot own overlapping patterns. A layer cannot forbid itself or its own package patterns. Every forbidden layer must be declared.

[Layer import](checks/SOLID-D/layer-import.md) enforces named restrictions independently of the older logic and implementation lists. An import forbidden by several declarations produces one finding. An explicit ban also applies to data-only uses of `net/http`. Existing logic-package exceptions still apply when no explicit layer bans that import.

[Interface contract](checks/SOLID-D/interface-contract.md) requires an exact owner import path and a unique owner and interface pair. Each contract lists one or more distinct Go method names. Embedded methods count. A moved owner behind an alias is reported at the alias. If an owner is loaded but the declaration disappeared, the check reports the missing declaration. Scanning only the new package cannot establish what happened at the original owner. Such contracts appear as `unverified` until the owner is included and typed.

## Upgrading from v0.8.0

The stable CLI now enforces both checks. A named layer or the combination of `logic_packages` and `implementation_packages` activates import restrictions. Each entry under `contracts` activates an interface policy. Projects without these settings get no new findings. Both checks remain outside the package-scoped plugins.

Review current findings with `solidlint check -fail=false ./...` before upgrading an enforcement job. Existing explicit enables still work. To defer one check, remove any explicit enable for that ID and list it under `disabled_checks`. The [graduation review](evaluations/architecture.md) records the cases, controls and coverage limits.
