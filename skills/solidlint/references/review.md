# Review examples

Run from the module root. Keep reports private and outside the checkout. Run commands separately so a finding exit does not prevent investigation. Record each exit immediately and retain stderr.

## Agent reports

Start with a planning summary. Substitute your actual package for the edit loop. A file target loads its package and directory targets recurse.

```sh
reports=$(mktemp -d)
solidlint check -format=agent -agent-out="$reports/plan.json" -summary -fail=false ./...
solidlint check -format=agent -agent-out="$reports/edit.json" -limit=3 ./path/to/package
```

Choose **one** Git mode. Replace HEAD with the intended base commit for branch review. Both include staged and unstaged work.

* To identify new findings, compare full scans under current policy. An incomplete base is an error.

```sh
solidlint check -format=agent -agent-out="$reports/review.json" -limit=5 -max-bytes=4096 -new-from=HEAD ./...
```

* For faster feedback, check changed packages and transitive importers. Program checks still cover the requested workspace. Existing findings can appear. Check stderr for fallback to a full scan.

```sh
solidlint check -format=agent -agent-out="$reports/affected.json" -limit=5 -changed-from=HEAD ./...
```

When help lists `-agent-detail`, start with the default index for a saved report. Use `-agent-detail=message` for inline diagnostics or `-agent-detail=advice` when reviewing multiple remediation suggestions. For one finding use offline explanation. Byte limits constrain stdout. Token counts depend on the tokenizer.

Set `ref` to a displayed hexadecimal reference from the chosen scan and use its matching file. Summary and display limits leave the saved results intact. If a prefix is ambiguous, use more digits from that report's full fingerprint (8–64 digits total). Offline lookup needs no checkout, paths or scan flags.

```sh
solidlint explain "$ref" -from-report="$reports/review.json"
```

For a before/after comparison, repeat the same scan with a fresh output path. Compare full fingerprints, never report-local prefixes. For a full gate without Git or package narrowing, use the repository's required command. A basic default is `solidlint check ./...`.

## Plan and verify a change

Use the installed build's `help` and `snapshot -h` to confirm availability.
Replace the example symbol and base, keep the same build and selection
throughout, and preserve each command's exit and warnings.

```sh
reports=$(mktemp -d)
solidlint snapshot -extended -out="$reports/start.json" ./...
solidlint plan-change -symbol=Repository -operation=split_interface -format=agent ./...
solidlint edit-context -symbol=Repository -tests -format=agent ./...
solidlint similar -symbol=Repository -format=agent ./...
solidlint rules -symbol=Repository -format=agent ./...
solidlint blast-radius -symbol=Repository -format=agent ./...
```

Inspect exceptions, API changes and unresolved consumers. For two existing
patch files, use `simulate -ranked -before="$reports/start.json" -candidate=one.patch -candidate=two.patch ./...` before editing. A ranking is a comparison of static evidence. Check each candidate's limitations and exercise the selected implementation.

```sh
solidlint affected-tests -from=HEAD -format=agent ./...
# Run relevant behavior tests and the project's required validation.
solidlint review -before="$reports/start.json" -from=HEAD -format=agent ./...
```

Review against an existing session for edits made after an initially dirty
tree. Git scope includes earlier work. Separate observed, possible, unresolved
and truncated paths. Test suggestions with incomplete coverage cannot justify
skipping a package. A review exits 2 for an operational error, 1 for a failing
stage or enforced diagnostic, and 0 for successful static stages. Seven change
diagnostics are advisory by default. Only opt in to enforcement or declare a
preserved API when the project or task requires it.

## Architecture review

Use the subcommands listed in `solidlint help`. Set `reports` as above and replace Repository with the actual name. Inspect the candidates for ambiguous names. Read the sites and check that the concrete implementation supports the required methods.

```sh
solidlint context -interface=Repository -format=json ./...
solidlint policy -format=agent ./...
solidlint impact -from=HEAD ./...
solidlint snapshot -out="$reports/before.json" ./...
```

Run simulation **before editing**. Supply independent patches relative to the module root, or to the directory containing the active `go.work` on builds with workspace support. Use the same explicit module targets throughout. Check the installed version before using Git renames, local replacements or manifest changes. A changed module manifest requires review. After the actual edit, verify the same selection. Use an optional `-focus` with a fingerprint from the snapshot to require resolution while still checking the whole scope.

```sh
solidlint simulate -before="$reports/before.json" -candidate=split.patch -candidate=inject.patch ./...
solidlint verify -before="$reports/before.json" ./...
go test ./...
```

Snapshot exit 0 means capture succeeded. Verification and impact return 0 for PASS, 1 for REGRESSION or REVIEW_REQUIRED, 2 for errors. Inspect the reasons and remaining groups. A PASS only describes the static comparison. Run the normal full gate too.

## v0.7 fallback

Use ordinary JSON and a live explanation. This example uses jq to preview five results and select the first if present. Inspect the JSON array directly if jq is unavailable. Stop on a check error.

```sh
reports=$(mktemp -d)
solidlint check -format=json -fail=false ./... > "$reports/review.json"
echo "check exit $?"
jq '{total:length, sample:.[0:5] | map({id,file,line,severity,fingerprint})}' "$reports/review.json"
fp=$(jq -r '.[0].fingerprint // empty' "$reports/review.json")
if [ -n "$fp" ]; then solidlint explain "$fp" ./...; fi
```

For Git review, add the chosen Git flag to the check. Live explanation reruns analysis. Use the same sources, policy, environment and targets. Ordinary JSON cannot supply offline lookup or establish complete coverage. Preserve warnings and run the full gate separately.
