package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ExtroNovosib/solidify/internal/report"
)

func readReview(t *testing.T, path string) report.AgentReview {
	t.Helper()
	r, err := report.ReadAgentReview(bytes.NewReader(workflowRead(t, path)))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAgentReviewOffline(t *testing.T) {
	dir := t.TempDir()
	writeCLIModule(t, dir, "")
	out := filepath.Join(t.TempDir(), "review.json")
	args := []string{"check", "-format=agent", "-agent-out", out, "-json-out", out + ".json", "-stats-out", out + ".stats", "-sarif-out", out + ".sarif", dir}
	scan := invokeCode(t, 1, args...)
	r := readReview(t, out)
	if len(r.Findings) == 0 || len(r.Modules) != 2 || r.Modules["example.com/clifixture"] != "example.com/clifixture" || r.Totals.Visible != r.Totals.BeforeSuppression || !json.Valid(workflowRead(t, out+".sarif")) {
		t.Fatalf("incomplete report %s", scan.stdout)
	}
	if data := workflowRead(t, out); bytes.Contains(data, []byte(dir)) || bytes.Contains(data, []byte("func NewService(")) {
		t.Fatal("report copied checkout path or source")
	}
	for path, v := range map[string]any{out + ".json": r.Findings, out + ".stats": r.Stats} {
		expected, err := json.Marshal(v)
		var b bytes.Buffer
		if err != nil || json.Compact(&b, workflowRead(t, path)) != nil || !bytes.Equal(b.Bytes(), expected) {
			t.Fatalf("inconsistent report %s", path)
		}
	}
	first := r.Findings[0]
	if !strings.Contains(scan.stdout, first.Fingerprint[:8]) {
		t.Fatal(scan.stdout)
	}
	live := invokeCode(t, 0, "explain", first.Fingerprint, "-format=json", dir)
	moved := filepath.Join(t.TempDir(), "moved.json")
	if err := os.Rename(out, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	t.Chdir(t.TempDir())
	workflowFile(t, ".solidify.yml", "invalid: [")
	for _, f := range r.Findings {
		got := invokeCode(t, 0, "explain", strings.ToUpper(f.Fingerprint[:9]), "-from-report", moved)
		if !strings.Contains(got.stdout, f.Fingerprint) || !strings.Contains(got.stdout, r.Details[f.Fingerprint].Remediation) || got.stderr != "" {
			t.Fatal(got)
		}
	}
	offline := invokeCode(t, 0, "explain", first.Fingerprint, "-format=json", "-from-report="+moved)
	var before, after map[string]json.RawMessage
	if json.Unmarshal([]byte(live.stdout), &before) != nil || json.Unmarshal([]byte(offline.stdout), &after) != nil || !bytes.Equal(before["findings"], after["findings"]) || after["source"] != nil {
		t.Fatalf("offline mismatch %s", offline.stdout)
	}
	for _, prefix := range []string{"abc", "badinput", strings.Repeat("a", 65), strings.Repeat("0", 64)} {
		invokeCode(t, 2, "explain", prefix, "-from-report", moved)
	}
	for _, extra := range []string{".", "-tests", "-profile=stable", "-format=sarif", "-cache=false"} {
		invokeCode(t, 2, "explain", first.Fingerprint, "-from-report", moved, extra)
	}
}

func TestAgentLimitsAndReports(t *testing.T) {
	dir := t.TempDir()
	writeCLIModule(t, dir, "")
	out := filepath.Join(t.TempDir(), "agent.json")
	args := []string{"check", "-format=agent", "-agent-out", out, dir}
	summary := invokeCode(t, 1, append(args, "-summary")...)
	r := readReview(t, out)
	if len(r.Findings) == 0 || strings.Contains(summary.stdout, r.Findings[0].Fingerprint[:8]) || strings.Contains(summary.stdout, "omitted=0") || strings.Contains(summary.stdout, "at-or-above=0") {
		t.Fatal(summary.stdout)
	}
	if got := invokeCode(t, 1, append(args, "-limit=0")...); got.stdout != summary.stdout {
		t.Fatal(got)
	}
	if got := invokeCode(t, 0, append(args, "-fail=false", "-limit=1")...); !strings.Contains(got.stdout, "fail=false") {
		t.Fatal(got)
	}
	if got := readReview(t, out); len(got.Findings) != len(r.Findings) || got.Fail {
		t.Fatal("limits modified findings or fail policy was lost")
	}
	for _, extra := range [][]string{{"-limit=-1"}, {"-max-bytes=0"}, {"-max-bytes=1"}, {"-limit=0", "-summary"}, {"-group-by=package"}, {"-details"}, {"-json-out", out}, {"-baseline", out}, {"-stats-out", out}, {"-sarif-out", out}} {
		invokeCode(t, 2, append(args, extra...)...)
	}
	for _, args := range [][]string{{"check", "-summary"}, {"check", "-agent-out="}, {"stats", "-agent-out", out}, {"check", "-from-report", out}, {"check", "-format=json", "-limit=1"}, {"check", "-agent-out", filepath.Join(dir, "service.go")}} {
		invokeCode(t, 2, args...)
	}
	prev := workflowRead(t, out)
	err := writeReport(out, func(w io.Writer) error { _, _ = io.WriteString(w, "partial"); return errors.New("interrupted") })
	if err == nil || !bytes.Equal(prev, workflowRead(t, out)) {
		t.Fatal("failed write replaced old report")
	}
}

func TestAgentFilteringAndCoverage(t *testing.T) {
	dir := t.TempDir()
	writeCLIModule(t, dir, "")
	out := filepath.Join(t.TempDir(), "report")
	base := out + ".baseline"
	invokeCode(t, 1, "check", "-write-baseline", base, "-baseline-reason", "fixture debt", dir)
	workflowFile(t, filepath.Join(dir, "other.go"), "package clifixture\n//solidlint:ignore SOLID-I/fat-interface reviewed fixture\ntype Port interface{A();B();C();D();E();F();G();H();I()}\n")
	args := []string{"check", "-format=agent", "-agent-out", out, "-baseline", base, dir}
	got := invokeCode(t, 0, args...)
	r := readReview(t, out)
	if r.Totals.BeforeSuppression != r.Totals.AfterSuppression+1 || r.Totals.AfterExclusions < 1 || r.Totals.AfterBaseline != 0 || len(r.Findings) != 0 || !strings.Contains(got.stdout, "visible=0") {
		t.Fatalf("%+v %s", r.Totals, got.stdout)
	}
	fallback := invokeCode(t, 0, append(args, "-changed-from=HEAD")...)
	if !strings.Contains(fallback.stdout, "full-fallback") || len(readReview(t, out).Stats.Warnings) == 0 {
		t.Fatal(fallback)
	}
	workflowFile(t, filepath.Join(dir, "broken.go"), "package clifixture\nvar _ Undefined\n")
	bad := invokeCode(t, 0, append(args, "-fail=false")...)
	if !strings.Contains(bad.stdout, "incomplete-types=") || strings.Contains(bad.stdout, "incomplete-types=0") || len(readReview(t, out).Stats.Warnings) == 0 {
		t.Fatal(bad)
	}
	invokeCode(t, 2, append(args, "-analysis=types")...)
}

func TestAgentGitComparison(t *testing.T) {
	dir := t.TempDir()
	writeCLIModule(t, dir, "")
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=Lint", "-c", "user.email=test@example.com", "commit", "-qm", "fixture"}} {
		if _, err := git(dir, []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}, args...); err != nil {
			t.Fatal(err)
		}
	}
	workflowFile(t, filepath.Join(dir, "added.go"), "package clifixture\ntype Port interface{A();B();C();D();E();F();G();H();I()}\n")
	out := filepath.Join(t.TempDir(), "report")
	got := invokeCode(t, 1, "check", "-format=agent", "-new-from=HEAD", "-agent-out", out, "-summary", dir)
	r := readReview(t, out)
	if r.Scope != "new-from" || r.Revision != "HEAD" || r.Totals.AfterBaseline <= 1 || r.Totals.Visible != 1 || !strings.Contains(got.stdout, "new=1 existing=") || !strings.Contains(got.stdout, "omitted=1") {
		t.Fatalf("%+v %s", r.Totals, got.stdout)
	}
}

func TestAgentImportPathAndMultipleModules(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	work := filepath.Join(root, "go.work")
	workflowFile(t, work, "go 1.25.0\nuse (\n ./a\n ./b\n)\n")
	t.Setenv("GOWORK", work)
	for _, name := range []string{"a", "b"} {
		workflowFile(t, filepath.Join(root, name, "go.mod"), "module example.com/"+name+"\ngo 1.25.0\n")
		workflowFile(t, filepath.Join(root, name, "port.go"), "package "+name+"\ntype Port interface{A();B();C();D();E();F();G();H();I()}\n")
	}
	out := filepath.Join(t.TempDir(), "review.json")
	args := []string{"check", "-agent-out", out, "-json-out", out + ".json", "-format=agent", "-cache=false"}
	invokeCode(t, 1, append(args, "example.com/a")...)
	single := readReview(t, out)
	if len(single.Findings) != 1 || single.Findings[0].File != "port.go" || single.Targets[0] != "example.com/a" {
		t.Fatalf("import target: %v %v", single.Targets, single.Findings)
	}
	for _, targets := range [][]string{{"./a", "./b"}, {"./b", "./a"}, {filepath.Join(root, "a"), filepath.Join(root, "b")}} {
		scan := invokeCode(t, 1, append(args, targets...)...)
		r := readReview(t, out)
		if len(r.Findings) != 2 || bytes.Contains(workflowRead(t, out), []byte(root)) || strings.Contains(scan.stdout, root) {
			t.Fatalf("unexpected workspace output %s", scan.stdout)
		}
		var canonical []struct{ Fingerprint string }
		if err := json.Unmarshal(workflowRead(t, out+".json"), &canonical); err != nil || len(canonical) != 2 {
			t.Fatal("missing canonical findings")
		}
		for k, f := range r.Findings {
			mod := r.Modules[r.Details[f.Fingerprint].Package]
			if mod == "" || f.File != mod+"/port.go" || !strings.Contains(scan.stdout, f.File) || f.Fingerprint != canonical[k].Fingerprint {
				t.Fatalf("file=%s module=%s fingerprint=%s, %s", f.File, mod, f.Fingerprint, scan.stdout)
			}
		}
	}
}

func TestAgentProgressiveDetail(t *testing.T) {
	out := filepath.Join(t.TempDir(), "findings.json")
	args := []string{"check", "-format=agent", "-agent-out", out, "-fail=false", "./testdata/violations"}
	run := func(detail string) string {
		t.Helper()
		return invokeCode(t, 0, append(args, "-agent-detail="+detail)...).stdout
	}
	index := invokeCode(t, 0, args...).stdout
	message, advice := run("message"), run("advice")
	if index != run("index") || len(index) >= len(message) || len(message) >= len(advice) || strings.Contains(message, " advice=") || !strings.Contains(advice, " advice=") {
		t.Fatalf("unexpected agent output: %s / %s / %s", index, message, advice)
	}
	for _, f := range readReview(t, out).Findings {
		if !strings.Contains(index, f.Fingerprint[:8]) {
			t.Fatal("index lost a lookup")
		}
	}
	invokeCode(t, 2, append(args, "-agent-detail=bad")...)
	invokeCode(t, 2, "check", "-agent-detail=index")
}
