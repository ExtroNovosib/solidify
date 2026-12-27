package integration_test

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
	"github.com/ExtroNovosib/solidify/internal/cli"
	"github.com/ExtroNovosib/solidify/internal/report"
)

type agentCase struct {
	Variant, Verdict string
	Findings         int
	Relationships    []string
}

func agentRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func agentWrite(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func agentCommand(t *testing.T, name string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), name, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

func agentModule(t *testing.T, data, variant string) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	fixture := "violations"
	if variant == "clean" {
		fixture = "clean"
		agentWrite(t, "go.mod", "module tempmod\n\ngo 1.22\n")
	}
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(data, fixture))); err != nil {
		t.Fatal(err)
	}
	// Mirror TestWorkflowGitComparisons. Its git helper is private to package cli.
	agentCommand(t, "git", "init", "-q")
	agentCommand(t, "git", "add", ".")
	agentCommand(t, "git", "-c", "user.name=Lint", "-c", "user.email=test@example.com", "commit", "-qm", "fixture")
}

func agentVariant(t *testing.T, fixtures, variant string) string {
	t.Helper()
	if variant == "clean" {
		return ""
	}
	src := agentRead(t, "violations.go")
	test := agentRead(t, filepath.Join(fixtures, "panic_test.go.txt"))
	switch variant {
	case "original":
	case "narrow":
		src = strings.Replace(src, "UseRepository(r Repository)", "UseRepository(r interface{ Save(string) error })", 1)
	case "caller":
		src += "\nfunc TryWrite() error { return UseRepository(&ReadOnlyRepository{}) }\n"
		test = strings.Replace(test, "UseRepository(&ReadOnlyRepository{})", "TryWrite()", 1)
	case "split":
		before, _, ok := strings.Cut(src, "type Repository interface")
		_, after, end := strings.Cut(src, "// ---- ISP violation: a fat interface ----")
		if !ok || !end {
			t.Fatal("Repository fixture boundaries changed")
		}
		src = strings.Replace(before, "\t\"errors\"\n", "", 1) + agentRead(t, filepath.Join(fixtures, "split.go.txt")) + after
		test = agentRead(t, filepath.Join(fixtures, "split_test.go.txt"))
	default:
		t.Fatalf("unknown variant %q", variant)
	}
	agentWrite(t, "violations.go", src)
	return test
}

type agentScan struct {
	capturedCLIResult
	stats        analyzer.ExecutionStats
	fingerprints map[string]string
}

func measureAgent(t *testing.T, want int, profile, mode string, flags ...string) agentScan {
	t.Helper()
	stats := filepath.Join(t.TempDir(), "stats.json")
	args := []string{"check", "-format=json", "-profile=" + profile, "-analysis=" + mode, "-stats-out=" + stats}
	args = append(args, flags...)
	args = append(args, "./...")
	s := agentScan{capturedCLIResult: runCLICaptured(t, cli.BuildInfo{Version: "dev", Commit: "test"}, args), fingerprints: map[string]string{}}
	t.Logf("%v exit=%d stdout=%s stderr=%q", args, s.code, s.stdout, s.stderr)
	if s.code != want {
		t.Fatalf("want exit %d, got %d: %s", want, s.code, s.stderr)
	}
	if want == 2 {
		return s
	}
	if err := json.Unmarshal([]byte(agentRead(t, stats)), &s.stats); err != nil {
		t.Fatal(err)
	}
	t.Logf("coverage=%+v scope=%+v groups=%+v", s.stats.CheckCoverage, s.stats.Packages, s.stats.Groups)
	if len(s.stats.Packages) == 0 || len(s.stats.CheckCoverage) == 0 {
		t.Fatal("missing analysis evidence")
	}
	var findings []struct{ Fingerprint, Identity string }
	if err := json.Unmarshal([]byte(s.stdout), &findings); err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		if len(f.Fingerprint) != 64 || f.Identity == "" {
			t.Fatalf("invalid finding %+v", f)
		}
		s.fingerprints[f.Fingerprint] = f.Identity
	}
	if len(findings) != len(s.fingerprints) {
		t.Fatal("duplicate fingerprint")
	}
	return s
}

func agentRelationships(t *testing.T, base agentScan) map[string]string {
	t.Helper()
	links := map[string]string{}
	for fp, id := range base.fingerprints {
		switch {
		case strings.HasPrefix(id, "stub-implementation;method=Save;interface=Repository;"):
			links[fp] = "Save stub"
		case strings.HasPrefix(id, "stub-implementation;method=Delete;interface=Repository;"):
			links[fp] = "Delete stub"
		case id == "usage-ratio;function=UseRepository;parameter=r;methods=Save":
			links[fp] = "UseRepository calls Save"
		}
	}
	if len(links) != 3 {
		t.Fatalf("unexpected original relationships %v", links)
	}
	return links
}

func TestAgentEvaluation(t *testing.T) {
	data := filepath.Join(integrationRepositoryRoot(t), "testdata")
	fixtures := filepath.Join(data, "evaluation", "agent")
	var cases []agentCase
	if err := json.Unmarshal([]byte(agentRead(t, filepath.Join(fixtures, "manifest.json"))), &cases); err != nil {
		t.Fatal(err)
	}
	agentModule(t, data, "original")
	review := filepath.Join(t.TempDir(), "review.json")
	base := measureAgent(t, 1, "all", "types", "-cache=false", "-agent-out="+review)
	before := captureAgentSnapshot(t)
	links := agentRelationships(t, base)
	save := checkOfflineGroup(t, review, links)
	seen := map[string]bool{}
	for _, c := range cases {
		if seen[c.Variant] {
			t.Fatalf("duplicate %q", c.Variant)
		}
		seen[c.Variant] = true
		t.Run(c.Variant, func(t *testing.T) {
			if c.Variant != "original" {
				agentModule(t, data, c.Variant)
			}
			snapshot := before
			if c.Variant == "clean" {
				snapshot = captureAgentSnapshot(t)
			}
			behavior := agentVariant(t, fixtures, c.Variant)
			exit := 1
			if c.Findings == 0 {
				exit = 0
			}
			s := base
			if c.Variant != "original" {
				s = measureAgent(t, exit, "all", "types", "-cache=false")
			}
			if len(s.fingerprints) != c.Findings {
				t.Fatalf("got %d findings, want %d", len(s.fingerprints), c.Findings)
			}
			checkAgentComparison(t, c, snapshot, save, links)
			switch c.Variant {
			case "original":
				checkAgentMatrix(t, base)
			case "caller":
				if s.stdout != base.stdout {
					t.Error("new caller changed full report")
				}
				diff := measureAgent(t, 0, "all", "types", "-cache=false", "-new-from=HEAD")
				if strings.TrimSpace(diff.stdout) != "[]" {
					t.Fatalf("unexpected new findings %s", diff.stdout)
				}
			}
			if c.Variant != "clean" {
				expected := maps.Clone(base.fingerprints)
				var retained []string
				for fp, link := range links {
					if slices.Contains(c.Relationships, link) {
						retained = append(retained, link)
					} else {
						delete(expected, fp)
					}
				}
				slices.Sort(retained)
				slices.Sort(c.Relationships)
				if !slices.Equal(retained, c.Relationships) || !maps.Equal(expected, s.fingerprints) {
					t.Fatalf("expected relationships %v, fingerprints %v, got %v", c.Relationships, expected, s.fingerprints)
				}
				if !slices.Equal(s.stats.Packages, base.stats.Packages) || !slices.Equal(s.stats.CheckCoverage, base.stats.CheckCoverage) {
					t.Fatal("variant changed scope or coverage")
				}
				agentWrite(t, "capability_test.go", behavior)
				agentCommand(t, "go", "test", "-count=1", "-run", "^TestCapabilities$", ".")
			}

		})
	}
	for _, name := range []string{"original", "narrow", "caller", "split", "clean"} {
		if !seen[name] {
			t.Errorf("missing evaluation %s", name)
		}
	}
}

func checkAgentMatrix(t *testing.T, base agentScan) {
	t.Helper()
	want := []analyzer.PackageAnalysisStats{{Package: "tempmod", TypeComplete: true}, {Package: "tempmod/database", TypeComplete: true}}
	if !slices.Equal(base.stats.Packages, want) {
		t.Fatalf("unexpected scope %+v", base.stats.Packages)
	}
	statuses := map[string]int{}
	for _, c := range base.stats.CheckCoverage {
		statuses[c.Status]++
		if strings.HasPrefix(string(c.Check), "SOLID-I/") && c.Status != "complete" {
			t.Errorf("incomplete ISP coverage %+v", c)
		}
	}
	if !maps.Equal(statuses, map[string]int{"complete": 27, "configuration-unavailable": 7}) {
		t.Fatalf("unexpected coverage %v", statuses)
	}
	cache := "-cache-dir=" + t.TempDir()
	for _, warm := range []bool{false, true} {
		s := measureAgent(t, 1, "all", "types", cache)
		if s.stdout != base.stdout || !slices.Equal(s.stats.CheckCoverage, base.stats.CheckCoverage) || !slices.Equal(s.stats.Packages, base.stats.Packages) {
			t.Fatal("cache changed report, coverage or scope")
		}
		hits, misses := 0, 0
		for _, g := range s.stats.Groups {
			hits += g.CacheHits
			misses += g.CacheMisses
		}
		if warm && hits == 0 || !warm && (hits != 0 || misses == 0) {
			t.Fatalf("warm=%v hits=%d misses=%d", warm, hits, misses)
		}
	}
	stable := measureAgent(t, 1, "stable", "types", "-cache=false")
	if len(stable.stats.SelectedChecks) != 9 || len(base.stats.SelectedChecks) != 34 {
		t.Fatal("unexpected profile selection")
	}
	agentWrite(t, "broken.go", "package violations\nimport _ \"tempmod/absent\"\n")
	strict := measureAgent(t, 2, "all", "types", "-cache=false")
	syntax := measureAgent(t, 1, "all", "syntax", "-cache=false")
	auto := measureAgent(t, 1, "all", "auto", "-cache=false")
	if !strings.Contains(strict.stderr, "tempmod/absent") || !strings.Contains(auto.stderr, "type resolution incomplete") || strings.Contains(syntax.stderr, "tempmod/absent") {
		t.Fatal("incorrect import diagnostics")
	}
	for _, s := range []agentScan{syntax, auto} {
		if s.stats.Packages[0].TypeComplete || slices.Equal(s.stats.CheckCoverage, base.stats.CheckCoverage) {
			t.Fatal("degraded coverage hidden")
		}
	}
	if err := os.Remove("broken.go"); err != nil {
		t.Fatal(err)
	}
}

func agentWorkflow(t *testing.T, exit int, args ...string) string {
	t.Helper()
	if args[0] != "explain" {
		args = append(args, "-profile=all", "-analysis=types", "-cache=false", "./...")
	}
	r := runCLICaptured(t, cli.BuildInfo{Version: "dev", Commit: "test"}, args)
	t.Logf("%v exit=%d", args, r.code)
	if r.code != exit {
		t.Fatalf("want exit %d: %s\n%s", exit, r.stderr, r.stdout)
	}
	return r.stdout
}

func captureAgentSnapshot(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "snapshot.json")
	agentWorkflow(t, 0, "snapshot", "-out="+path)
	return path
}

func checkOfflineGroup(t *testing.T, path string, links map[string]string) string {
	t.Helper()
	review, err := report.ReadAgentReview(strings.NewReader(agentRead(t, path)))
	if err != nil {
		t.Fatal(err)
	}
	var save string
	for fp, label := range links {
		groups := review.Related(fp)
		if len(groups) != 1 || groups[0].Key != "SOLID-I:tempmod.Repository" || !slices.Equal(slices.Sorted(slices.Values(groups[0].Fingerprints)), slices.Sorted(maps.Keys(links))) {
			t.Fatalf("%s: expected one shared Repository investigation, got %+v", label, groups)
		}
		if label == "Save stub" {
			save = fp
		}
	}
	if save == "" {
		t.Fatal("no Save finding")
	}
	t.Run("offline", func(t *testing.T) {
		t.Chdir(t.TempDir())
		t.Setenv("PATH", "")
		out := agentWorkflow(t, 0, "explain", save[:8], "-from-report="+path)
		for _, evidence := range []string{"ReadOnlyRepository.Save unconditionally panics", "ReadOnlyRepository.Delete returns errors.ErrUnsupported", "UseRepository calls (tempmod.Repository).Save", "Suggested tests:"} {
			if !strings.Contains(out, evidence) {
				t.Errorf("missing %q in %s", evidence, out)
			}
		}
	})
	return save
}

func checkAgentComparison(t *testing.T, c agentCase, before, save string, links map[string]string) {
	t.Helper()
	args := []string{"verify", "-before=" + before}
	if c.Variant == "original" || c.Variant == "split" {
		args = append(args, "-focus="+save)
	}
	want, exit := "PASS", 0
	if c.Verdict == "review" {
		want, exit = "REVIEW_REQUIRED", 1
	} else if c.Verdict != "safe" {
		t.Fatalf("unknown expectation %q", c.Verdict)
	}
	check := func(args ...string) {
		t.Helper()
		out := agentWorkflow(t, exit, append(args, "-format=json")...)
		var v report.Verification
		if err := json.Unmarshal([]byte(out), &v); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s verdict=%s unchanged=%d changes=%v reasons=%v", args[0], v.Verdict, v.Unchanged, v.Changes, v.Reasons)
		if v.Verdict != want || v.Behavior != "untested" || v.Unchanged != c.Findings {
			t.Fatalf("want %s, untested, %d unchanged: %s", want, c.Findings, out)
		}
		absent := maps.Clone(links)
		maps.DeleteFunc(absent, func(_, label string) bool { return c.Variant == "clean" || slices.Contains(c.Relationships, label) })
		for _, change := range v.Changes {
			if change.State != "absent" || absent[change.Fingerprint] == "" {
				t.Fatalf("unexpected change %+v", change)
			}
			delete(absent, change.Fingerprint)
		}
		if len(absent) != 0 {
			t.Fatalf("missing removals %v", absent)
		}
		switch c.Variant {
		case "original", "narrow":
			if len(v.Remaining) != 1 || !slices.Contains(v.Remaining[0].Fingerprints, save) || len(v.Remaining[0].Fingerprints) != len(c.Relationships) {
				t.Fatalf("incorrect unresolved group %+v", v.Remaining)
			}
		case "caller":
			if len(v.Risks) != 1 || v.Risks[0].Kind != "stub-call" || v.Risks[0].Fingerprint != save || !strings.Contains(v.Risks[0].Summary, "TryWrite") || len(v.Risks[0].Evidence) < 3 {
				t.Fatalf("expected TryWrite to reach Save: %+v", v.Risks)
			}
		case "split", "clean":
			if len(v.Risks)+len(v.Remaining) != 0 {
				t.Fatalf("unexpected risks %+v, remaining %+v", v.Risks, v.Remaining)
			}
		}
	}
	check(args...)
	if c.Variant == "caller" || c.Variant == "split" || c.Variant == "narrow" {
		check("impact", "-from=HEAD")
	}
}
