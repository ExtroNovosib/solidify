package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
	configpkg "github.com/ExtroNovosib/solidify/internal/config"
)

func workflowFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func workflowRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func invokeCode(t *testing.T, want int, args ...string) invocationResult {
	t.Helper()
	got := captureInvocation(t, args)
	if got.code != want {
		t.Fatalf("%v: exit %d want %d: %.300s %.200s", args, got.code, want, got.stderr, got.stdout)
	}
	return got
}

func TestWorkflowMultipleReports(t *testing.T) {
	dir := t.TempDir()
	writeCLIModule(t, dir, "")
	reports := filepath.Join(t.TempDir(), "reports")
	findings, sarif, stats := reports+"/issues.json", reports+"/report.sarif", reports+"/stats.json"
	result := invokeCode(t, 1, "check", dir, "-format=json", "-timings", "-json-out", findings, "-sarif-out", sarif, "-stats-out", stats)
	if !strings.Contains(result.stderr, "timings_ns=") || !bytes.Equal([]byte(result.stdout), workflowRead(t, findings)) {
		t.Fatal("stdout or diagnostics mismatch")
	}
	var rows []struct{ Fingerprint string }
	var s analyzer.ExecutionStats
	if err := json.Unmarshal(workflowRead(t, findings), &rows); err != nil || len(rows) == 0 {
		t.Fatal(err)
	}
	if err := json.Unmarshal(workflowRead(t, stats), &s); err != nil || len(s.Packages) != 2 {
		t.Fatalf("stats %v %+v", err, s)
	}
	if !json.Valid(workflowRead(t, sarif)) || !strings.Contains(string(workflowRead(t, sarif)), "2.1.0") {
		t.Fatal("missing SARIF")
	}
	explain := invokeCode(t, 0, "explain", rows[0].Fingerprint, dir)
	if !strings.Contains(explain.stdout, "Evidence:") || !strings.Contains(explain.stdout, "solidlint checks explain") {
		t.Fatal(explain.stdout)
	}
	detail := invokeCode(t, 0, "explain", rows[0].Fingerprint, "-format=json", dir)
	if !json.Valid([]byte(detail.stdout)) || !strings.Contains(detail.stdout, "Service") {
		t.Fatal(detail.stdout)
	}
	invokeCode(t, 2, "explain", "bogus", dir)
	invokeCode(t, 2, "explain", strings.Repeat("0", 64), dir)
	for _, format := range []string{"text", "github", "markdown"} {
		args := []string{"check", "-fail=false", "-format=" + format, dir}
		if format != "github" {
			args = append(args, "-group-by=package")
		}
		out := invokeCode(t, 0, args...)
		if !strings.Contains(out.stdout, "SOLID-D/concrete-dependency") {
			t.Fatal(out.stdout)
		}
	}
	for _, args := range [][]string{
		{"check", "-json-out", findings, "-stats-out", findings, dir},
		{"check", "-stats-out", reports, dir},
		{"check", "-json-out", filepath.Join(dir, "service.go"), dir},
		{"check", "-group-by=file", dir},
		{"stats", "-format=github", dir},
		{"baseline", "update", "-changed-from=HEAD", dir},
		{"check", "-new-from=HEAD", "-changed-from=HEAD", dir},
		{"watch", "-interval=0s", dir},
		{"check", "-interval=1s", dir},
		{"stats", "-json-out", findings, dir},
		{"check", "-previous", findings, dir},
		{"check", "-write-baseline", findings, "-new-from=HEAD", dir},
	} {
		invokeCode(t, 2, args...)
	}
}

func TestAnnotationEscapingAndMarkdown(t *testing.T) {
	var buf bytes.Buffer
	issue := analyzer.Issue{Severity: analyzer.SeverityNote, Check: analyzer.CheckSRPLargeType, Message: "A%\r\n::error:: <script> |[x]"}
	issue.Pos.Filename = "x,y:z%.go"
	issue.Pos.Line, issue.Pos.Column = 5, 1
	issues := []analyzer.Issue{issue}
	if err := githubAnnotations(&buf, issues); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if strings.Count(got, "\n") != 1 || !strings.Contains(got, "::notice file=x%2Cy%3Az%25.go") || !strings.Contains(got, "A%25%0D%0A") {
		t.Fatal(got)
	}
	buf.Reset()
	if err := markdownReport(&buf, issues, true); err != nil || strings.Contains(buf.String(), "<script>") {
		t.Fatal(err, buf.String())
	}
}

func TestWorkflowGitComparisons(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	writeCLIModule(t, dir, "")
	other := filepath.Join(dir, "other/other.go")
	workflowFile(t, other, "package other\n")
	runGit := func(args ...string) string {
		t.Helper()
		out, err := git(dir, []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	runGit("init", "-q")
	runGit("add", ".")
	runGit("-c", "user.name=Lint", "-c", "user.email=test@example.com", "commit", "-qm", "fixture")
	dep := filepath.Join(dir, "dep/dep.go")
	workflowFile(t, dep, string(workflowRead(t, dep))+"\n// internal change\n")
	runGit("add", "dep/dep.go")
	scope := invokeCode(t, 0, "stats", "-changed-from=HEAD", "-format=json", dir)
	var stats analyzer.ExecutionStats
	if err := json.Unmarshal([]byte(scope.stdout), &stats); err != nil {
		t.Fatal(err)
	}
	if len(stats.Packages) != 3 {
		t.Fatalf("missing packages %s", scope.stdout)
	}
	for _, p := range stats.Packages {
		if p.SkippedLocal != strings.HasSuffix(p.Package, "/other") {
			t.Fatalf("%v %v", stats.Packages, stats.Warnings)
		}
	}
	service := filepath.Join(dir, "service.go")
	workflowFile(t, service, "\n\n"+string(workflowRead(t, service)))
	status := runGit("status", "--porcelain")
	old := invokeCode(t, 0, "check", "-new-from=HEAD", "-format=json", dir)
	if strings.TrimSpace(old.stdout) != "[]" {
		t.Fatal(old.stdout)
	}
	if runGit("status", "--porcelain") != status {
		t.Fatal("comparison changed the working tree or index")
	}
	newSrc := "package other\n\ntype Wide interface{A();B();C();D();E();F();G();H();I()}\n"
	workflowFile(t, other, newSrc)
	added := invokeCode(t, 1, "check", "-new-from=HEAD", dir)
	if !strings.Contains(added.stdout, "Wide") || strings.Contains(added.stdout, "Service") {
		t.Fatal(added.stdout)
	}
	invokeCode(t, 2, "check", "-new-from=unknown-ref", dir)
	for _, name := range []string{"go.sum", "ignored.txt"} {
		workflowFile(t, filepath.Join(dir, name), "")
		full := invokeCode(t, 0, "check", "-changed-from=HEAD", "-fail=false", dir)
		if !strings.Contains(full.stderr, "scanning all packages") || !strings.Contains(full.stdout, "Service") {
			t.Fatal(full)
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	workflowFile(t, other, "//go:build !excluded\n\n"+newSrc)
	if _, why := changedSources(checkOptions{paths: []string{dir}, workflowFlags: workflowFlags{changedFrom: "HEAD"}}); !strings.Contains(why, "build constraints") {
		t.Fatal(why)
	}
}

func TestWorkflowBaselineAndEvaluation(t *testing.T) {
	dir := t.TempDir()
	writeCLIModule(t, dir, "")
	base := filepath.Join(t.TempDir(), "baseline.json")
	report := filepath.Join(t.TempDir(), "results.json")
	invokeCode(t, 0, "baseline", "init", "-baseline", base, "-baseline-reason", "reviewed project debt", dir)
	saved := workflowRead(t, base)
	invokeCode(t, 0, "check", "-fail=false", "-json-out", report, dir)
	workflowFile(t, filepath.Join(dir, "wide.go"), "package clifixture\ntype Wide interface{A();B();C();D();E();F();G();H();I()}\n//solidlint:ignore SOLID-I/fat-interface reviewed port\ntype Hidden interface{A();B();C();D();E();F();G();H();I()}\n")
	out := invokeCode(t, 0, "evaluate", "-format=json", "-baseline", base, "-previous", report, "-compare-threshold=max_interface_methods=10", dir)
	var e evaluation
	if err := json.Unmarshal([]byte(out.stdout), &e); err != nil {
		t.Fatal(err)
	}
	if e.Previous == nil || e.Thresholds == nil || len(e.Previous.Added) != 1 || len(e.Thresholds.Removed) != 1 || len(e.Recurring) == 0 || e.Suppressions["SOLID-I/fat-interface"]["reviewed port"] != 1 {
		t.Fatalf("unexpected evaluation %.700s", out.stdout)
	}
	if !bytes.Equal(saved, workflowRead(t, base)) {
		t.Fatal("evaluation changed baseline")
	}
	invokeCode(t, 0, "evaluate", "-baseline", base, "-previous", report, "-compare-threshold=max_interface_methods=10", dir)
	invokeCode(t, 2, "evaluate", "-previous", base, dir)
	workflowFile(t, filepath.Join(dir, "service.go"), "package clifixture\n")
	for _, format := range []string{"json", "text"} {
		diff := invokeCode(t, 1, "baseline", "diff", "-details", "-format="+format, "-baseline", base, dir)
		if !strings.Contains(diff.stdout, "Wide") || !strings.Contains(diff.stdout, "reviewed") {
			t.Fatal(diff.stdout)
		}
	}
}

func TestWorkflowSetupAndDoctor(t *testing.T) {
	for target, choice := range integrations {
		dir := t.TempDir()
		args := []string{"init", "-target=" + target, "-dir", dir}
		invokeCode(t, 0, args...)
		if target != "golangci" {
			if err := configpkg.Validate(filepath.Join(dir, ".solidlint.yml")); err != nil {
				t.Fatal(err)
			}
		}
		for _, file := range choice.files {
			data := workflowRead(t, filepath.Join(dir, file.path))
			if strings.HasSuffix(file.path, ".yml") || strings.HasSuffix(file.path, ".yaml") {
				if err := yaml.Unmarshal(data, &map[string]any{}); err != nil {
					t.Fatal(err)
				}
			}
		}
		invokeCode(t, 2, args...)
		invokeCode(t, 0, append(args, "-force")...)
	}
	dir := t.TempDir()
	writeCLIModule(t, dir, "profile: stable\n")
	invokeCode(t, 0, "init", "-target=make", "-dir", dir)
	if _, err := os.Stat(filepath.Join(dir, ".solidlint.yml")); !os.IsNotExist(err) {
		t.Fatal("conflicting config generated")
	}
	invokeCode(t, 2, "init", "-target=xyz", "-dir", dir)
	diag := invokeCode(t, 0, "doctor", "-format=json", dir)
	var env environmentReport
	wantCLI := []analyzer.CheckID{analyzer.CheckOCPTypeDispatch, analyzer.CheckDIPLayerImport, analyzer.CheckDIPInterfaceContract}
	if err := json.Unmarshal([]byte(diag.stdout), &env); err != nil || len(env.Plugin) != 6 || !slices.Equal(env.CLIOnly, wantCLI) || len(env.Warnings) != 0 {
		t.Fatal(err, diag)
	}
	invokeCode(t, 0, "doctor", dir)
	explicit := invokeCode(t, 0, "doctor", "-enable-checks=SOLID-D/interface-contract", dir)
	if !strings.Contains(explicit.stdout, "Warning SOLID-D/interface-contract:") {
		t.Fatal("doctor missed an explicitly enabled contract with no policy", explicit)
	}
	writeCLIModule(t, dir, "architecture:\n  logic_packages: [example.com/clifixture]\n")
	partial := invokeCode(t, 0, "doctor", dir)
	if !strings.Contains(partial.stdout, "Warning SOLID-D/layer-import: configure architecture.layers or both") {
		t.Fatal("doctor missed an incomplete layer policy", partial)
	}
	workflowFile(t, filepath.Join(dir, ".solidlint.yml"), "profile: stable\n")
	invokeCode(t, 2, "doctor", dir)
}

func TestWorkflowWatch(t *testing.T) {
	dir := t.TempDir()
	writeCLIModule(t, dir, "")
	opts := checkOptions{paths: []string{dir}, workflowFlags: workflowFlags{interval: time.Millisecond}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	scans := 0
	code := watchLoop(ctx, opts, func() int {
		scans++
		if scans == 3 {
			cancel()
			return 1
		}
		workflowFile(t, filepath.Join(dir, "service.go"), fmt.Sprintf("package clifixture\n%s", strings.Repeat("\n", scans)))
		return 0
	})
	if code != 1 || scans != 3 {
		t.Fatalf("exit %d after %d scans", code, scans)
	}
}

func TestExpandedFindingsDoNotChangeReports(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "cache")
	var previous []byte
	for i := range 2 {
		path := filepath.Join(dir, "report.json")
		scan := invokeCode(t, 0, "check", "-fail=false", "-group-by=package", "-details", "-cache-debug", "-cache-dir", cache, "-json-out", path, "./testdata/violations")
		if !strings.Contains(scan.stderr, "source_reads=0") || !strings.Contains(scan.stdout, "Possible extraction candidates") || !strings.Contains(scan.stdout, "CreateUser") || !strings.Contains(scan.stdout, "DeleteUser") {
			t.Fatalf("missing digest reuse or method clusters: %s %.200s", scan.stderr, scan.stdout)
		}
		data := workflowRead(t, path)
		if i > 0 && (!bytes.Equal(previous, data) || !strings.Contains(scan.stderr, "misses=0")) {
			t.Fatalf("warm report or diagnostic mismatch: %s", scan.stderr)
		}
		previous = data
	}
	ref := invokeCode(t, 0, "check", "-cache=false", "-fail=false", "-format=json", "./testdata/violations")
	if !bytes.Equal(previous, []byte(ref.stdout)) {
		t.Fatal("expansion modified canonical findings")
	}
}

func TestWorkflowSetupCollisionPreflight(t *testing.T) {
	dir := t.TempDir()
	workflowFile(t, filepath.Join(dir, ".golangci.yml"), "preserve")
	invokeCode(t, 2, "init", "-target=golangci", "-dir", dir)
	if _, err := os.Stat(filepath.Join(dir, ".custom-gcl.yml")); !os.IsNotExist(err) {
		t.Fatal("partial setup after conflict")
	}
	if data := workflowRead(t, filepath.Join(dir, ".golangci.yml")); string(data) != "preserve" {
		t.Fatal("overwritten settings")
	}
}

func TestWorkflowChangedScopeFallback(t *testing.T) {
	dir := t.TempDir()
	writeCLIModule(t, dir, "")
	for _, test := range []struct {
		name     string
		files    []string
		analysis string
	}{
		{"unknown input", []string{filepath.Join(dir, "absent.go")}, "types"},
		{"missing types", []string{filepath.Join(dir, "service.go")}, "syntax"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := analyzer.DefaultConfig()
			cfg.CacheEnabled = false
			cfg.AnalysisMode = test.analysis
			plan, err := analyzer.NewExecutionPlan(cfg, map[analyzer.Rule]bool{analyzer.RuleDIP: true}, analyzer.SurfaceCLI)
			if err != nil {
				t.Fatal(err)
			}
			pkgs, _, err := analyzer.LoadWorkspace([]string{dir}, false, test.analysis)
			if err != nil {
				t.Fatal(err)
			}
			_, s := analyzer.RunWithOptions(pkgs, cfg, plan, analyzer.RunOptions{ChangedFiles: test.files})
			if len(s.Warnings) == 0 || len(s.Groups) == 0 || s.Groups[0].Executions != len(pkgs) {
				t.Fatalf("expected full package check: %+v", s)
			}
		})
	}
}

func TestWatchExternalControlAndSymlink(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "app")
	lib := filepath.Join(dir, "source")
	work := filepath.Join(dir, "outside", "go.work")
	writeCLIModule(t, root, "")
	workflowFile(t, filepath.Join(lib, "go.mod"), "module example.com/lib\n\ngo 1.25.0\n")
	source := filepath.Join(lib, "lib.go")
	workflowFile(t, source, "package lib\n")
	link := filepath.Join(dir, "link")
	if err := os.Symlink(lib, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	t.Setenv("GOWORK", work)
	opts := checkOptions{session: &analyzer.WorkspaceSession{}, paths: []string{root}}
	snapshot := func() string {
		t.Helper()
		value, err := watchSnapshot(opts)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	const layout = "go 1.26.0\nuse (\n ../app\n ../link\n)\n"
	workflowFile(t, work, layout)
	first := snapshot()
	if snapshot() != first {
		t.Fatal("unchanged workspace retriggered watch")
	}
	workflowFile(t, work, layout+"// control changed\n")
	next := snapshot()
	if next == first {
		t.Fatal("external go.work edit was missed")
	}
	workflowFile(t, source, "package lib\ntype Port interface { Close() }\n")
	if snapshot() == next {
		t.Fatal("edit under symlinked workspace root was missed")
	}
}
