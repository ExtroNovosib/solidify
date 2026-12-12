# Review threshold changes

Use `evaluate` to test a specific change or `tune` to get suggestions for
review. Both commands honor the selected profile, analysis mode, target
configuration, exclusions and source suppressions. Both report findings
before baseline filtering. You can pass `-baseline` to see which findings
already represent accepted debt. Neither command changes the configuration,
source files or baseline.

## Test one or more settings

From a checkout, run the generic repository example.

```sh
solidlint evaluate -compare-threshold=max_interface_methods=10 \
  ./testdata/evaluation/edges/generics
```

The interface `Repository[T]` declares nine methods. With the default limit
of eight, `nearThreshold` counts one `SOLID-I/fat-interface` finding. The
trial limit of ten removes that finding. The report includes the subject,
repository-relative file, line, column, fingerprint, measured value and
comparison against the two limits. A finding contributes at most once to
`nearThreshold` when a triggering metric is within one unit of its boundary.

Use `-threshold` to override the starting policy. Repeat `-compare-threshold`
to test several overrides together in one additional scan. For individual
effects, run each override separately.

```sh
solidlint evaluate -format=json -threshold=max_interface_methods=10 \
  -compare-threshold=max_interface_methods=8 ./...
```

In JSON, `thresholdComparison.added` and `thresholdComparison.removed` retain
the fingerprint arrays. Each entry in `thresholdComparison.details` identifies
the change, finding and location. Its `metrics` list names the matching
configuration keys, values, comparators, `oldThreshold` and `newThreshold`.
Interactions between checks or changes to a group of related sites can
affect a finding with no directly recorded measurement for that key. Such
entries have an empty `metrics` list. Inspect `alternative` for the settings
tested and try the overrides individually. See the [workflow guide](workflows.md#evaluate-a-policy)
for comparison with a prior findings report.

## Get suggestions from current findings

```sh
solidlint tune ./...
solidlint tune -format=json -baseline=.solidlint-baseline.json ./...
```

The sample consists of **triggering measurements on unsuppressed findings**
before baseline filtering. Clean declarations and suppressed findings do not
contribute measurements. Only settings with recorded measurements appear.
Inspect incomplete packages and skipped checks before interpreting the sample.

- `tuning.distributions` gives the current setting, comparator, sample count,
  minimum, median and maximum. At least three measurements are required for
  a suggestion. The report omits any suggestion outside the setting's valid
  range.
- `tuning.frequentSuppressions` ranks checks with at least two suppressed
  findings by match count. One file directive can match multiple findings.
  The `suppressions` object shows counts by check and reason.
- `alternative` lists the proposed overrides. When there are suggestions,
  a second scan tests them together and reports the actual added, removed
  and unchanged fingerprints in `thresholdComparison`. Without suggestions,
  the command skips this scan.

For each setting, the command orders triggering values by distance from
the current boundary. It picks the nearest-rank 25th percentile and proposes
the closest integer threshold that would stop that value from triggering.
For example, interface sizes of 9, 10 and 15 at a limit of 8 suggest trying
9. A check triggered by `value >= 10` would need a limit of 11 to exclude
the value 10. Ties can remove many findings at once. Multiple conditions
can also keep a finding active after one metric stops triggering.

Review the individual removals and repeated suppression reasons before
adopting any suggestion. A frequently observed pattern can still deserve
attention. To test a single suggestion, copy its `-compare-threshold` flag
into `solidlint evaluate`. To keep a reviewed setting, edit the configuration
explicitly and rerun `solidlint check` with the same targets. The `tune`
command disables the solidlint analysis cache and writes its report to
standard output. A completed review exits 0 even when it finds issues.
