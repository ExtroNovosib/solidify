package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v5"

	"github.com/ExtroNovosib/solidify/internal/report"
)

func reviewSchemas(t *testing.T) *jsonschema.Compiler {
	t.Helper()
	c := workflowSchemas(t)
	for _, name := range []string{"snapshot-v2", "simulation-v2", "review-v1"} {
		path := filepath.Join("schemas", "solidlint-"+name+".schema.json")
		if err := c.AddResource("https://github.com/ExtroNovosib/solidify/"+filepath.ToSlash(path), bytes.NewReader(workflowRead(t, path))); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func checkV2Schema(t *testing.T, c *jsonschema.Compiler, name, data, field string) {
	t.Helper()
	schema, err := c.Compile("https://github.com/ExtroNovosib/solidify/schemas/solidlint-" + name + "-v2.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err = json.Unmarshal([]byte(data), &value); err != nil {
		t.Fatal(err)
	}
	if err = schema.Validate(value); err != nil {
		t.Fatalf("%+v", err)
	}
	delete(value, field)
	if schema.Validate(value) == nil {
		t.Fatalf("accepted %s without %s", name, field)
	}
}

func runReviewJSON(t *testing.T, code int, args ...string) (report.Consolidated, string) {
	t.Helper()
	r := invokeCode(t, code, append([]string{"review", "-format=json", "./..."}, args...)...)
	var out report.Consolidated
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil || out.ExitCode != code || out.Behavior != "untested" {
		t.Fatal(err, out.ExitCode, r.stderr)
	}
	return out, r.stdout
}

func TestWorkflowOutputSchemaConsolidatedStages(t *testing.T) {
	c := reviewSchemas(t)
	file := setupBoundary(t)
	out, data := runReviewJSON(t, 1, "-before", file, "-from=HEAD")
	if out.Check.ExitCode != 1 || out.Verify.ExitCode != 0 || out.Impact.ExitCode != 0 || out.Impact.Revision == "" || len(out.Alternatives) < 2 || len(out.Limitations) == 0 {
		t.Fatalf("unexpected stage codes %d/%d/%d, alternatives %d, limitations %v", out.Check.ExitCode, out.Verify.ExitCode, out.Impact.ExitCode, len(out.Alternatives), out.Limitations)
	}
	checkWorkflowSchema(t, c, "review", data, func(m map[string]any) { delete(m, "check") })
	out, _ = runReviewJSON(t, 2, "-before", file, "-from=unresolvable-base")
	if out.Check.Review == nil || out.Verify.Result == nil || out.Impact.Error == "" {
		t.Fatal("missing independent evidence")
	}
	out, data = runReviewJSON(t, 2, "-before=missing", "-from=HEAD")
	if out.Verify.Error == "" || out.Impact.Result == nil || len(out.Check.Review.Findings) != 3 {
		t.Fatal("missing independent Git stage")
	}
	checkWorkflowSchema(t, c, "review", data, func(m map[string]any) { m["exitCode"] = 0.5 })
	out, _ = runReviewJSON(t, 0, "-from=HEAD", "-fail=false")
	if out.Check.ExitCode != 0 || out.Verify != nil || out.Impact.Result.Verdict != "PASS" {
		t.Fatal("unexpected report-only check")
	}
	workflowFile(t, "repo.go", splitBoundary)
	out, _ = runReviewJSON(t, 0, "-before", file, "-from=HEAD")
	if out.Verdict != "PASS" || len(out.Diagnostics) != 0 {
		t.Fatal(out.Verdict, out.Diagnostics)
	}
	out, data = runReviewJSON(t, 1, "-before", file, "-change-scope=internal", "-enforce-change=unnecessary-api-change")
	if out.Verify.ExitCode != 0 || len(out.Diagnostics) == 0 || !out.Diagnostics[0].Enforced {
		t.Fatal(out.Diagnostics)
	}
	checkWorkflowSchema(t, c, "review", data, func(m map[string]any) { m["diagnostics"].([]any)[0].(map[string]any)["confidence"] = "certain" })
}

func TestConsolidatedStrictBaseline(t *testing.T) {
	file := setupBoundary(t)
	invokeCode(t, 0, "check", "-write-baseline=base.json", "-baseline-reason=reviewed debt", "-fail=false")
	workflowFile(t, "repo.go", splitBoundary)
	out, _ := runReviewJSON(t, 2, "-before", file, "-baseline=base.json", "-baseline-stale=error")
	if out.Check.ExitCode != 1 || out.Verify.ExitCode != 2 || !strings.Contains(out.Check.Error, "stale") {
		t.Fatal(out)
	}
}

func TestWorkflowOutputSchemaConsolidatedExtendedEvidence(t *testing.T) {
	c := reviewSchemas(t)
	before := setupBoundary(t)
	workflowFile(t, "repo.go", changeBefore)
	invokeCode(t, 0, "snapshot", "-out", before, "-extended", "./...")
	checkV2Schema(t, c, "snapshot", string(workflowRead(t, before)), "routines")
	verifyInvocation(t, 0, before)
	workflowFile(t, "repo.go", changeAfter)
	out, data := runReviewJSON(t, 0, "-before", before)
	for _, id := range []string{"complexity-redistribution", "responsibility-relocation", "contract-weakening", "dependency-leak", "introduced-fake-abstraction"} {
		if !slices.ContainsFunc(out.Diagnostics, func(d report.ChangeDiagnostic) bool {
			return d.ID == id && !d.Enforced && d.Before != d.After && len(d.Locations) > 0
		}) {
			t.Fatalf("missing %s in %v", id, out.Diagnostics)
		}
	}
	checkWorkflowSchema(t, c, "review", data, func(m map[string]any) { delete(m, "behavior") })
	result := invokeCode(t, 1, "review", "-before", before, "-enforce-change=dependency-leak", "./...")
	if !strings.Contains(result.stdout, "dependency-leak") {
		t.Fatal(result.stdout)
	}
}

const changeBefore = `package sample
type DB struct{}
func (DB) Save() {}
type Port interface { Save() }
type Contract interface { Get(); Save() }
type Service struct{ Store Port }
type Writer struct{ Store DB }
func Work(n int) int { if n<0{return -n};if n==0{return 1};return n }
func (Service) calculate(n int) int { if n<1{return n};if n>10{return 10};return n+2 }
`
const changeAfter = `package sample
type DB struct{}
func (DB) Save() {}
type Port interface { Save() }
type Contract interface { Save() }
type Service struct{ Store DB }
type Writer struct{ Store NewPort }
type NewPort interface { Save() }
func Work(n int) int { return helper(n) }
func helper(n int) int { if n<0{return -n};if n==0{return 1};return n }
func (Writer) calculate(n int) int { if n<1{return n};if n>10{return 10};return n+2 }
`

func TestConsolidatedSuppression(t *testing.T) {
	file := setupBoundary(t)
	workflowFile(t, "repo.go", strings.Replace(boundarySource, "func UseRepository", "//solidlint:ignore SOLID-I/usage-ratio reviewed compatibility\nfunc UseRepository", 1))
	out, _ := runReviewJSON(t, 1, "-before", file)
	if len(out.Diagnostics) != 1 || out.Diagnostics[0].ID != "suppression-regression" || !strings.Contains(out.Diagnostics[0].After, "reviewed") {
		t.Fatal(out.Diagnostics)
	}
}

func TestWorkflowOutputSchemaConsolidatedRanking(t *testing.T) {
	c := reviewSchemas(t)
	file := setupBoundary(t)
	invokeCode(t, 0, "snapshot", "-out", file, "-extended", "./...")
	split := candidateForTest(t, "split", splitBoundary)
	broken := candidateForTest(t, "broken", "package\n")
	r := invokeCode(t, 2, "simulate", "-ranked", "-format=json", "-before", file, broken, split, "./...")
	checkV2Schema(t, c, "simulation", r.stdout, "ranking")
	var out struct{ Ranking report.Ranking }
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil || "-candidate="+out.Ranking.Winner != split {
		t.Fatal(err, out)
	}
	pass := report.Verification{Verdict: "PASS"}
	a := simulation{Candidate: "a", Result: &pass, Files: 2}
	b := simulation{Candidate: "b", Result: &pass, Files: 2}
	if rankSimulations([]simulation{a, b}, "").Winner != "" {
		t.Fatal("winner on tie")
	}
	b.Files = 1
	if rankSimulations([]simulation{a, b}, "").Winner != "b" {
		t.Fatal("missing scope tie break")
	}
	if rankSimulations([]simulation{a, b}, "unresolved").Winner != "" {
		t.Fatal("recommended unresolved target")
	}
	changed := pass
	changed.RemovedAPI = []string{"pkg.Call"}
	b.Result = &changed
	if rankSimulations([]simulation{a, b}, "").Winner != "" {
		t.Fatal("winner despite incomparable scope and contract")
	}
}

func TestConsolidatedInvalidOptionsAndLayout(t *testing.T) {
	file := setupBoundary(t)
	for _, flags := range [][]string{{}, {"-from=HEAD", "-focus=abcdef12"}, {"-from=HEAD", "-change-scope=guess"}, {"-before", file, "-enforce-change=unknown"}, {"-from=HEAD", "-enforce-change=unnecessary-api-change"}, {"-from=HEAD", "-extended"}, {"-before", file, "-ranked"}} {
		invokeCode(t, 2, append([]string{"review"}, flags...)...)
	}
	workflowFile(t, "go.mod", "module example.com/sample\n\ngo 1.26.0\nreplace example.com/lib => ./missing\n")
	out, _ := runReviewJSON(t, 2, "-before", file)
	if out.Check.ExitCode != 1 || out.Check.Review == nil || out.Verify.ExitCode != 2 || !strings.Contains(out.Verify.Error, "replacement") {
		t.Fatal(out.Check, out.Verify)
	}
}

func TestConsolidatedSyntaxAndFocus(t *testing.T) {
	file := setupBoundary(t)
	s, err := loadSnapshot(file)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := runReviewJSON(t, 1, "-before", file, "-focus="+s.Review.Findings[0].Fingerprint[:12])
	if out.Verify.Result.Verdict != "REVIEW_REQUIRED" || len(out.Verify.Result.Remaining) == 0 {
		t.Fatal(out.Verify)
	}
	out, _ = runReviewJSON(t, 1, "-before", file, "-analysis=syntax", "-change-scope=internal")
	if len(out.Diagnostics) != 0 || !strings.Contains(strings.Join(out.Limitations, " "), "incomplete type coverage") {
		t.Fatal(out.Diagnostics, out.Limitations)
	}
}

func TestConsolidatedSingleCurrentAnalysis(t *testing.T) {
	file := setupBoundary(t)
	cache := t.TempDir()
	// The analyzer emits one diagnostic per cache-enabled scan. Git bases
	// run with caching disabled. A second current scan would also turn cold
	// misses into hits and change the coverage reported by that stage.
	result := invokeCode(t, 1, "review", "-before", file, "-from=HEAD", "-format=json", "-cache-debug", "-cache-dir", cache, "./...")
	var out report.Consolidated
	if err := json.Unmarshal([]byte(result.stdout), &out); err != nil {
		t.Fatal(err)
	}
	if strings.Count(result.stderr, "cache location=") != 1 || !strings.Contains(result.stderr, "hits=0 ") {
		t.Fatalf("expected one cold current scan: %s", result.stderr)
	}
	groups := out.Check.Review.Stats.Groups
	if !slices.Equal(groups, out.Verify.Result.Coverage.Groups) || !slices.Equal(groups, out.Impact.Result.Coverage.Groups) {
		t.Fatal("comparisons did not share current execution statistics")
	}
}

func TestConsolidatedPolicyDispositions(t *testing.T) {
	file := setupBoundary(t)
	const wide = "package sample\ntype Wide interface { A(); B(); C(); D(); E(); F(); G(); H(); I() }\n"
	workflowFile(t, "repo.go", wide)
	invokeCode(t, 0, "snapshot", "-out", file, "./...")
	for _, tc := range []struct{ flag, evidence string }{
		{"-max-interface-methods=10", "max_interface_methods changed from 8 to 10"},
		{"-rules=S", "check no longer selected"},
	} {
		out, _ := runReviewJSON(t, 1, "-before", file, tc.flag)
		if len(out.Diagnostics) != 1 || out.Diagnostics[0].ID != "suppression-regression" || out.Diagnostics[0].Confidence != "low" || !strings.Contains(out.Diagnostics[0].After, tc.evidence) || !strings.Contains(out.Diagnostics[0].Uncertainty, "Possible policy") || out.Verify.Result.Changes[0].State != "absent" {
			t.Fatalf("%s: %+v", tc.flag, out.Diagnostics)
		}
	}
	workflowFile(t, "repo.go", "package sample\ntype Wide interface { A() }\n")
	for _, flag := range []string{"-max-interface-methods=10", "-rules=S", "-max-params=10"} {
		out, _ := runReviewJSON(t, 1, "-before", file, flag)
		if slices.ContainsFunc(out.Diagnostics, func(d report.ChangeDiagnostic) bool { return d.ID == "suppression-regression" }) {
			t.Fatalf("real edit reported as suppression for %s: %+v", flag, out.Diagnostics)
		}
	}
}
