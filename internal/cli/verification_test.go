package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ExtroNovosib/solidify/internal/report"
)

const boundarySource = `package sample
import "errors"
type Repository interface{ Get() error; Save() error; Delete() error }
type ReadOnly struct{}
func (*ReadOnly) Get() error {return nil}
func (*ReadOnly) Save() error {panic("unsupported")}
func (*ReadOnly) Delete() error {return errors.ErrUnsupported}
func UseRepository(r Repository) error {return r.Save()}
`
const splitBoundary = `package sample
type Reader interface{Get() error}
type Writer interface{Save() error}
type ReadOnly struct{}
func (*ReadOnly) Get() error {return nil}
type RealWriter struct{}
func (*RealWriter) Save() error {return nil}
func UseRepository(r Writer) error {return r.Save()}
func Wire() error {return UseRepository(&RealWriter{})}
`

func setupBoundary(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("GOWORK", "off")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	workflowFile(t, "go.mod", "module example.com/sample\n\ngo 1.26.0\n")
	workflowFile(t, "repo.go", boundarySource)
	for _, cmd := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-qm", "fixture"}} {
		if _, err := git(root, nil, cmd...); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(t.TempDir(), "before.json")
	invokeCode(t, 0, "snapshot", "-out", out, "./...")
	return out
}

func verifyInvocation(t *testing.T, want int, before string, options ...string) report.Verification {
	t.Helper()
	r := invokeCode(t, want, append([]string{"verify", "-format=json", "-before", before, "./..."}, options...)...)
	var v report.Verification
	if err := json.Unmarshal([]byte(r.stdout), &v); err != nil {
		t.Fatal(err, r.stdout)
	}
	if v.Behavior != "untested" || (want == 0) != (v.Verdict == "PASS") {
		t.Fatalf("verdict %s %v", v.Verdict, v.Reasons)
	}
	return v
}

func TestSnapshotRefactoring(t *testing.T) {
	before := setupBoundary(t)
	s, err := loadSnapshot(before)
	if err != nil || len(s.Review.Findings) != 3 {
		t.Fatal(err, len(s.Review.Findings))
	}
	fp := s.Review.Findings[0].Fingerprint
	changed := verifyInvocation(t, 1, before, "-focus", fp)
	if len(changed.Remaining) == 0 {
		t.Fatal("missing targeted group")
	}
	workflowFile(t, "repo.go", "\n"+boundarySource)
	if v := verifyInvocation(t, 0, before); v.Unchanged != 3 {
		t.Fatal(v.Reasons)
	}
	workflowFile(t, "repo.go", strings.Replace(boundarySource, "r Repository", "r interface{Save() error}", 1))
	if v := verifyInvocation(t, 1, before); v.Verdict != "REVIEW_REQUIRED" || len(v.Remaining) == 0 || len(v.Changes) != 1 {
		t.Fatal(v.Reasons, v.Changes)
	}
	workflowFile(t, "repo.go", splitBoundary)
	if v := verifyInvocation(t, 0, before, "-focus", fp); len(v.Changes) != 3 {
		t.Fatal(v.Changes)
	}
	workflowFile(t, "elsewhere/new.go", "package elsewhere\ntype Wide interface {A();B();C();D();E();F();G();H();I()}\n")
	if v := verifyInvocation(t, 1, before, "-focus", fp); v.Verdict != "REGRESSION" {
		t.Fatal(v.Reasons)
	}
}

func TestSnapshotTrust(t *testing.T) {
	before := setupBoundary(t)
	for _, flags := range [][]string{{"-new-from=HEAD"}, {"-changed-from=HEAD"}, {"-limit=1"}, {"-summary"}, {"-max-bytes=4000"}, {"-write-baseline=other.json"}} {
		invokeCode(t, 2, append([]string{"snapshot", "-out", before}, flags...)...)
	}
	invokeCode(t, 2, "snapshot", "-out=repo.go")
	invokeCode(t, 2, "verify", "-before=missing")
	invokeCode(t, 2, "verify", "-before", before, "-focus=abcdef")
	invokeCode(t, 0, "check", "-fail=false", "-agent-out=ordinary.json")
	invokeCode(t, 2, "verify", "-before=ordinary.json")
	invokeCode(t, 2, "explain", "aaaaaaaa", "-from-report", before)
	verifyInvocation(t, 1, before, "-threshold=max_methods=25")
	verifyInvocation(t, 1, before, "-analysis=syntax")
	invokeCode(t, 0, "check", "-write-baseline=base.json", "-baseline-reason=reviewed legacy debt", "-fail=false")
	v := verifyInvocation(t, 1, before, "-baseline=base.json")
	if len(v.Changes) != 3 || v.Changes[0].State != "baselined" {
		t.Fatal(v.Changes)
	}
	workflowFile(t, "repo.go", strings.Replace(boundarySource, "func UseRepository", "//solidlint:ignore SOLID-I/usage-ratio reviewed compatibility\nfunc UseRepository", 1))
	v = verifyInvocation(t, 1, before)
	if len(v.Changes) != 1 || v.Changes[0].State != "suppressed" || !strings.Contains(v.Changes[0].Reason, "reviewed") {
		t.Fatal(v.Changes)
	}
	workflowFile(t, "repo.go", boundarySource+"var x Undefined\n")
	verifyInvocation(t, 1, before)
	workflowFile(t, "repo.go", boundarySource)
	if err := os.Rename("repo.go", "moved.go"); err != nil {
		t.Fatal(err)
	}
	v = verifyInvocation(t, 1, before)
	if !slices.ContainsFunc(v.Changes, func(c report.Change) bool { return c.State == "possibly-moved" }) {
		t.Fatal(v.Changes)
	}
}

func TestImpactNewPath(t *testing.T) {
	before := setupBoundary(t)
	invokeCode(t, 2, "impact", "-from=absent")
	invokeCode(t, 0, "impact", "-from=HEAD", "./...")
	workflowFile(t, "caller.go", "package sample\nfunc TryWrite() error {return UseRepository(&ReadOnly{})}\n")
	for _, phase := range []string{"untracked", "staged", "modified"} {
		if phase == "staged" {
			if _, err := git(".", nil, "add", "caller.go"); err != nil {
				t.Fatal(err)
			}
		}
		if phase == "modified" {
			workflowFile(t, "caller.go", "package sample\n\nfunc TryWrite() error {return UseRepository(&ReadOnly{})}\n")
		}
		status, _ := git(".", nil, "status", "--porcelain")
		result := invokeCode(t, 1, "impact", "-from=HEAD", "-format=json", "./...")
		var v report.Verification
		if json.Unmarshal([]byte(result.stdout), &v) != nil || len(v.Risks) != 1 || v.Risks[0].Kind != "stub-call" || len(v.Risks[0].Evidence) < 3 || len(v.Changes) != 0 {
			t.Fatalf("%s %v %v", phase, v.Risks, v.Changes)
		}
		if after, _ := git(".", nil, "status", "--porcelain"); status != after {
			t.Fatal("changed Git state")
		}
	}
	if v := verifyInvocation(t, 1, before); len(v.Risks) != 1 {
		t.Fatal(v.Risks)
	}
	if diff := invokeCode(t, 0, "check", "-new-from=HEAD", "-format=json", "./..."); strings.TrimSpace(diff.stdout) != "[]" {
		t.Fatal(diff.stdout)
	}
}

func candidateForTest(t *testing.T, name, src string) string {
	t.Helper()
	workflowFile(t, "repo.go", src)
	patch, err := git(".", nil, "diff", "--no-ext-diff", "--", "repo.go")
	if err != nil {
		t.Fatal(err)
	}
	workflowFile(t, "repo.go", boundarySource)
	path := filepath.Join(t.TempDir(), name+".diff")
	workflowFile(t, path, patch)
	return "-candidate=" + path
}

func TestSimulateIsolation(t *testing.T) {
	before := setupBoundary(t)
	narrow := candidateForTest(t, "narrow", strings.Replace(boundarySource, "r Repository", "r interface{Save() error}", 1))
	split := candidateForTest(t, "split", splitBoundary)
	broken := candidateForTest(t, "broken", "package\n")
	input := workflowRead(t, "repo.go")
	for _, order := range [][]string{{narrow, split, broken}, {broken, split, narrow}} {
		r := invokeCode(t, 2, append([]string{"simulate", "-format=json", "-before", before, "./..."}, order...)...)
		var decoded struct{ Candidates []simulation }
		if err := json.Unmarshal([]byte(r.stdout), &decoded); err != nil || len(decoded.Candidates) != 3 {
			t.Fatal(err, r.stdout)
		}
		for _, o := range decoded.Candidates {
			switch "-candidate=" + o.Candidate {
			case narrow:
				if o.Result == nil || o.Result.Verdict != "REVIEW_REQUIRED" {
					t.Fatal(o.Error)
				}
			case split:
				if o.Result == nil || o.Result.Verdict != "PASS" {
					t.Fatal(o.Error, o.Result)
				}
			case broken:
				if o.Error == "" {
					t.Fatal("missing parse failure")
				}
			}
		}
		if status, _ := git(".", nil, "status", "--porcelain"); status != "" || !bytes.Equal(input, workflowRead(t, "repo.go")) {
			t.Fatal(status)
		}
	}
	workflowFile(t, "repo.go", "\n"+boundarySource)
	invokeCode(t, 2, "simulate", "-before", before, split, "./...")
}

func TestCandidateRejectsUnsafeInput(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{"../outside.go", "sub/../../escape.go", "/absolute.go", ".git/hooks/a.go", "go.mod", "repo.go/../../x.go"} {
		patch := filepath.Join(t.TempDir(), "unsafe.patch")
		workflowFile(t, patch, fmt.Sprintf("--- /dev/null\n+++ b/%s\n@@ -0,0 +1 @@\n+package p\n", path))
		if err := applyCandidate(root, patch, map[string]bool{}); err == nil {
			t.Fatal(path)
		}
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := copySimulation(t.Context(), root, filepath.Join(t.TempDir(), "clone")); err == nil {
		t.Fatal("followed symlink")
	}
}

func TestSnapshotDispositions(t *testing.T) {
	before := setupBoundary(t)
	invokeCode(t, 0, "check", "-write-baseline=base.json", "-baseline-reason=reviewed legacy debt", "-fail=false")
	base := filepath.Join(t.TempDir(), "accepted.json")
	invokeCode(t, 0, "snapshot", "-baseline=base.json", "-out", base, "./...")
	raw := workflowRead(t, "base.json")
	workflowFile(t, "base.json", strings.ReplaceAll(string(raw), `"reason":`, `"expires":"2000-01-01","reason":`))
	v := verifyInvocation(t, 1, base, "-baseline=base.json")
	if len(v.Changes) != 3 || v.Changes[0].State != "expired" || v.Verdict != "REGRESSION" {
		t.Fatal(v.Changes, v.Reasons)
	}
	workflowFile(t, "keep.go", "package sample\n")
	workflowFile(t, "skip.yml", "exclude: [repo.go]\n")
	v = verifyInvocation(t, 1, before, "-config=skip.yml")
	if len(v.Changes) != 3 || v.Changes[0].State != "excluded" {
		t.Fatal(v.Changes, v.Reasons)
	}
	workflowFile(t, "repo.go", "// Code generated by test. DO NOT EDIT.\n"+boundarySource)
	verifyInvocation(t, 1, before)
}

func TestSnapshotSuppressedReceiver(t *testing.T) {
	before := setupBoundary(t)
	const sibling = `
type Other struct{}
func (*Other) Get() error {return nil}
func (*Other) Save() error {panic("unsupported")}
func (*Other) Delete() error {return nil}
`
	source := boundarySource + sibling
	workflowFile(t, "repo.go", source)
	invokeCode(t, 0, "snapshot", "-out", before, "./...")
	all, err := loadSnapshot(before)
	if err != nil {
		t.Fatal(err)
	}
	suppressed := strings.Replace(source, "func (*Other) Save", "//solidlint:ignore SOLID-I/stub-implementation compatibility adapter\nfunc (*Other) Save", 1)
	workflowFile(t, "repo.go", suppressed)
	after := filepath.Join(t.TempDir(), "hidden.json")
	invokeCode(t, 0, "snapshot", "-out", after, "./...")
	s, err := loadSnapshot(after)
	if err != nil || len(s.Hidden) != 1 || len(s.Review.Findings) != 3 {
		t.Fatal(err, s.Hidden)
	}
	h := s.Hidden[0]
	index, err := all.Review.Lookup(h.Fingerprint)
	if err != nil || all.Review.Findings[index].Line < 10 || h.Reason != "compatibility adapter" {
		t.Fatal(err, h)
	}
	canonical := invokeCode(t, 1, "check", "-format=json", "./...")
	for _, f := range s.Review.Findings {
		if !strings.Contains(canonical.stdout, f.Fingerprint) || f.Fingerprint == h.Fingerprint {
			t.Fatal(f.Fingerprint)
		}
	}
	workflowFile(t, "repo.go", strings.Replace(suppressed, "compatibility adapter", "legacy support", 1))
	v := verifyInvocation(t, 1, after)
	if len(v.Changes) != 1 || v.Changes[0].Reason != "legacy support" {
		t.Fatal(v.Changes)
	}
}

func TestSnapshotPortableSelection(t *testing.T) {
	before := setupBoundary(t)
	root := t.TempDir()
	for _, file := range []string{"go.mod", "repo.go"} {
		workflowFile(t, filepath.Join(root, file), string(workflowRead(t, file)))
	}
	invokeCode(t, 0, "verify", "-before", before, root)
	if _, err := git(".", nil, "mv", "repo.go", "moved.go"); err != nil {
		t.Fatal(err)
	}
	v := invokeCode(t, 1, "impact", "-format=json", "-from=HEAD", "./...")
	if !strings.Contains(v.stdout, "Git R100") {
		t.Fatal(v.stdout)
	}
	if err := os.Remove("moved.go"); err != nil {
		t.Fatal(err)
	}
	workflowFile(t, "keep.go", "package sample\n")
	removed := invokeCode(t, 0, "impact", "-format=json", "-from=HEAD", "./...")
	if !strings.Contains(removed.stdout, `"absent"`) {
		t.Fatal(removed.stdout)
	}
}

func TestSimulateIsolationInputs(t *testing.T) {
	before := setupBoundary(t)
	candidate := candidateForTest(t, "split", splitBoundary)
	t.Setenv("GOPACKAGESDRIVER", "/unavailable/driver")
	invokeCode(t, 2, "simulate", "-before", before, candidate, "./...")
	t.Setenv("GOPACKAGESDRIVER", "off")
	for _, path := range []string{"../outside", "./missing"} {
		workflowFile(t, "go.mod", "module example.com/sample\n\ngo 1.26.0\nreplace example.com/lib => "+path+"\n")
		got := invokeCode(t, 2, "simulate", "-before", before, candidate, "./...")
		if !strings.Contains(got.stderr, "replacement") {
			t.Fatal(got.stderr)
		}
	}
}

func TestSnapshotBuildScope(t *testing.T) {
	before := setupBoundary(t)
	s, err := loadSnapshot(before)
	if err != nil {
		t.Fatal(err)
	}
	workflowFile(t, "keep.go", "package sample\n")
	workflowFile(t, "repo.go", "//go:build solidlint_never\n\n"+boundarySource)
	v := verifyInvocation(t, 1, before, "-focus", s.Review.Findings[0].Fingerprint)
	if v.Verdict != "REVIEW_REQUIRED" || len(v.Changes) != 3 || v.Changes[0].State != "excluded" {
		t.Fatal(v.Reasons, v.Changes)
	}
	if err := os.Remove("repo.go"); err != nil {
		t.Fatal(err)
	}
	verifyInvocation(t, 0, before, "-focus", s.Review.Findings[0].Fingerprint)
}

func TestSimulateUnanalyzedEdits(t *testing.T) {
	before := setupBoundary(t)
	workflowFile(t, "a/valid.go", "package a\n")
	workflowFile(t, "b/valid.go", "package b\n")
	invokeCode(t, 0, "snapshot", "-out", before, "./a")
	const sibling = "--- /dev/null\n+++ b/b/broken.go\n@@ -0,0 +1 @@\n+package\n"
	const testOnly = "--- /dev/null\n+++ b/a/valid_test.go\n@@ -0,0 +1 @@\n+package a\n"
	const valid = "--- /dev/null\n+++ b/a/added.go\n@@ -0,0 +1 @@\n+package a\n"
	for _, data := range []string{sibling, testOnly, valid + sibling} {
		patch := filepath.Join(t.TempDir(), "candidate.diff")
		workflowFile(t, patch, data)
		got := invokeCode(t, 1, "simulate", "-before", before, "-candidate", patch, "./a")
		if !strings.Contains(got.stdout, "REVIEW_REQUIRED") || !strings.Contains(got.stdout, "unanalyzed source") {
			t.Fatal(got.stdout)
		}
	}
}

func TestContextSelectors(t *testing.T) {
	setupBoundary(t)
	workflowFile(t, "other/other.go", "package other\ntype Repository interface{Load() error}\nfunc NewRepository() Repository {return nil}\n")
	ambiguous := invokeCode(t, 2, "context", "-interface=Repository", "./...")
	for _, name := range []string{"example.com/sample.Repository", "example.com/sample/other.Repository"} {
		if !strings.Contains(ambiguous.stderr, name) {
			t.Fatal(ambiguous.stderr)
		}
	}
	invokeCode(t, 2, "context", "-interface=Repository", "-symbol=Repository", "./...")
	invokeCode(t, 2, "context", "-package=unknown", "./...")
	invokeCode(t, 0, "context", "-constructor=NewRepository", "./...")
	invokeCode(t, 0, "context", "-package=other", "-format=agent", "./...")
	for _, flag := range []string{"-symbol=example.com/sample.Repository", "-interface=example.com/sample.Repository"} {
		got := invokeCode(t, 0, "context", flag, "./...")
		for _, text := range []string{"UseRepository", "ReadOnly", "Save() error", "External consumers"} {
			if !strings.Contains(got.stdout, text) {
				t.Fatalf("missing %s: %s", text, got.stdout)
			}
		}
	}
}

func TestSimulateModuleLayouts(t *testing.T) {
	for _, mode := range []string{"relative", "absolute", "workspace", "explicit-workspace"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			t.Setenv("GOWORK", "off")
			lib := filepath.Join(root, "lib")
			mod := "module example.com/app\n\ngo 1.26.0\n"
			patchRoot := ""
			if strings.HasSuffix(mode, "workspace") {
				workflowFile(t, "go.work", "go 1.26.0\nuse (\n ./app\n ./lib\n)\n")
				t.Setenv("GOWORK", "auto")
				if mode == "explicit-workspace" {
					t.Setenv("GOWORK", filepath.Join(root, "go.work"))
				}
				patchRoot = "app/"
			} else {
				path := "../lib"
				if mode == "absolute" {
					path = filepath.ToSlash(lib)
				}
				mod += "require example.com/lib v0.0.0\nreplace example.com/lib => " + path + "\n"
			}
			workflowFile(t, "lib/go.mod", "module example.com/lib\n\ngo 1.24.0\n")
			workflowFile(t, "lib/lib.go", "package lib\nconst Value=1\n")
			workflowFile(t, "app/go.mod", mod)
			src := "package app\nimport \"example.com/lib\"\nconst A=lib.Value\n"
			workflowFile(t, "app/a.go", src)
			before := filepath.Join(t.TempDir(), "before.json")
			invokeCode(t, 0, "snapshot", "-analysis=types", "-out", before, "./app/...")
			simulatePatch := func(want int, name, body string) string {
				t.Helper()
				file := filepath.Join(t.TempDir(), "candidate.diff")
				workflowFile(t, file, "--- a/"+patchRoot+name+"\n+++ b/"+patchRoot+name+"\n"+body)
				res := invokeCode(t, want, "simulate", "-analysis=types", "-format=json", "-candidate", file, "-before", before, "./app/...")
				return res.stdout + res.stderr
			}
			edit := "@@ -3 +3 @@\n-const A=lib.Value\n+const A=lib.Value+1\n"
			simulatePatch(0, "a.go", edit)
			if got := simulatePatch(1, "go.mod", "@@ -3 +3 @@\n-go 1.26.0\n+go 1.25.0\n"); !strings.Contains(got, "module inputs changed") {
				t.Fatal(got)
			}
			if got := simulatePatch(2, "go.mod", "@@ -3,0 +4 @@\n+replace example.com/other => ../../escape\n"); !strings.Contains(got, "outside copied modules") {
				t.Fatal(got)
			}
			if string(workflowRead(t, "app/go.mod")) != mod || string(workflowRead(t, "app/a.go")) != src {
				t.Fatal("modified original")
			}
			workflowFile(t, "lib/lib.go", "package lib\nconst Value=2\n")
			if got := simulatePatch(2, "a.go", edit); !strings.Contains(got, "stale snapshot") {
				t.Fatal(got)
			}
		})
	}
}

func TestImpactThroughConstructorAndForwarder(t *testing.T) {
	before := setupBoundary(t)
	workflowFile(t, "caller.go", `package sample
 func NewRepository() Repository { return &ReadOnly{} }
 func Submit(r Repository) error { return UseRepository(r) }
 func Run() error { return Submit(NewRepository()) }
 `)
	for _, v := range []invocationResult{
		invokeCode(t, 1, "impact", "-from=HEAD", "-format=json", "./..."),
		invokeCode(t, 1, "verify", "-before", before, "-format=json", "./..."),
	} {
		var got report.Verification
		if json.Unmarshal([]byte(v.stdout), &got) != nil || len(got.Risks) != 1 || len(got.Changes) != 0 || len(got.Risks[0].Evidence) != 5 || !strings.Contains(got.Risks[0].Summary, "NewRepository") {
			t.Fatal(v.stdout)
		}
	}
}
