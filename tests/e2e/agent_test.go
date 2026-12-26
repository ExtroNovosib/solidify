package e2e_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAgentWorkflowProcess(t *testing.T) {
	root := repositoryRoot(t)
	binary := buildCLI(t, root)
	dir, reports := t.TempDir(), t.TempDir()
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(root, "testdata", "violations"))); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q")
	git("add", ".")
	git("-c", "user.name=Lint", "-c", "user.email=test@example.com", "commit", "-qm", "before")
	run := func(want int, args ...string) string {
		t.Helper()
		r := runCLI(t, binary, dir, args...)
		if r.exitCode != want {
			t.Fatalf("%v exit %d, want %d: %s\n%s", args, r.exitCode, want, r.stderr, r.stdout)
		}
		return r.stdout
	}
	run(0, "-version")
	run(0, "help")
	help := runCLI(t, binary, dir, "check", "-h")
	if help.exitCode != 0 {
		t.Fatal(help.stderr)
	}
	for _, flag := range []string{"-agent-out", "-summary", "-max-bytes"} {
		if !strings.Contains(help.stderr+help.stdout, flag) {
			t.Errorf("missing help for %s", flag)
		}
	}
	review := filepath.Join(reports, "plan.json")
	summary := run(0, "check", "-format=agent", "-agent-out="+review, "-summary", "-fail=false", "./...")
	if !strings.Contains(summary, "visible=") || !strings.Contains(summary, "omitted=") {
		t.Fatal(summary)
	}
	var context struct {
		Index struct {
			Symbols []struct {
				Qualified       string
				Implementations []string
			}
		}
	}
	out := run(0, "context", "-interface=Repository", "-format=json", "./...")
	if err := json.Unmarshal([]byte(out), &context); err != nil || len(context.Index.Symbols) != 1 || context.Index.Symbols[0].Qualified != "tempmod.Repository" || !slices.Contains(context.Index.Symbols[0].Implementations, "*tempmod.ReadOnlyRepository") {
		t.Fatal(err, out)
	}
	if policy := run(0, "policy", "-format=agent", "./..."); !strings.Contains(policy, `package="tempmod"`) || !strings.Contains(policy, "isp.consumer_packages=") {
		t.Fatal(policy)
	}
	before := filepath.Join(reports, "before.json")
	run(0, "snapshot", "-out="+before, "./...")
	run(2, "verify", "-before="+review, "./...")
	original := git("show", "HEAD:violations.go")
	source := filepath.Join(dir, "violations.go")
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	candidate := func(name, content string) string {
		t.Helper()
		write(source, content)
		patch := filepath.Join(reports, name+".patch")
		write(patch, git("diff", "--no-ext-diff", "--", "violations.go"))
		write(source, original)
		return patch
	}
	narrow := strings.Replace(original, "UseRepository(r Repository)", "UseRepository(r interface{ Save(string) error })", 1)
	splitSource, err := os.ReadFile(filepath.Join(root, "testdata", "evaluation", "agent", "split.go.txt"))
	if err != nil {
		t.Fatal(err)
	}
	start, _, _ := strings.Cut(original, "type Repository interface")
	_, end, _ := strings.Cut(original, "// ---- ISP violation: a fat interface ----")
	split := strings.Replace(start, "\t\"errors\"\n", "", 1) + string(splitSource) + end
	a, b := candidate("narrow", narrow), candidate("split", split)
	out = run(1, "simulate", "-format=json", "-before="+before, "-candidate="+a, "-candidate="+b, "./...")
	var simulation struct {
		Candidates []struct {
			Candidate string
			Result    struct{ Verdict string }
		}
	}
	if err := json.Unmarshal([]byte(out), &simulation); err != nil || len(simulation.Candidates) != 2 {
		t.Fatal(err, out)
	}
	expected := map[string]string{a: "REVIEW_REQUIRED", b: "PASS"}
	for _, c := range simulation.Candidates {
		if c.Result.Verdict == "" || expected[c.Candidate] != c.Result.Verdict {
			t.Fatal(out)
		}
		delete(expected, c.Candidate)
	}
	if status := git("status", "--porcelain"); status != "" {
		t.Fatalf("simulation changed the source tree: %s", status)
	}
	write(source, narrow)
	edit := filepath.Join(reports, "edit.json")
	run(1, "check", "-format=agent", "-agent-out="+edit, "-limit=3", "./...")
	var findings struct {
		Findings []struct{ Fingerprint string }
	}
	data, err := os.ReadFile(edit)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &findings); err != nil || len(findings.Findings) <= 3 || len(findings.Findings[0].Fingerprint) != 64 {
		t.Fatal(err, string(data))
	}
	fp := findings.Findings[0].Fingerprint
	if detail := run(0, "explain", fp[:8], "-from-report="+edit); !strings.Contains(detail, fp) {
		t.Fatal(detail)
	}
	run(0, "check", "-format=agent", "-agent-out="+filepath.Join(reports, "review.json"), "-limit=5", "-max-bytes=4096", "-new-from=HEAD", "./...")
	if out := run(1, "impact", "-from=HEAD", "./..."); !strings.Contains(out, "REVIEW_REQUIRED") {
		t.Fatal(out)
	}
	if out := run(1, "verify", "-before="+before, "./..."); !strings.Contains(out, "REVIEW_REQUIRED") {
		t.Fatal(out)
	}
	write(source, split)
	if out := run(0, "verify", "-before="+before, "./..."); !strings.Contains(out, "PASS") {
		t.Fatal(out)
	}
}
