package analyzer

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// BenchmarkWorkspaceSessionSingleFile exercises the same full plan and warm
// runner cache on both paths. Only the package loader varies. Use a disposable
// module copy for SOLIDLINT_BENCH_MODULE. No existing source is overwritten.
func BenchmarkWorkspaceSessionSingleFile(b *testing.B) {
	root := os.Getenv("SOLIDLINT_BENCH_MODULE")
	if root == "" {
		root = benchmarkSessionModule(b)
	}
	cfg := DefaultConfig()
	cfg.Profile = ProfileStable
	cfg.AnalysisMode = "types"
	plan, err := NewExecutionPlan(cfg, nil, SurfaceCLI)
	if err != nil {
		b.Fatal(err)
	}
	pkgs, _, err := LoadWorkspaceForPlan([]string{root}, false, cfg.AnalysisMode, plan)
	if err != nil {
		b.Fatal(err)
	}
	path, name := benchmarkSessionLeaf(b, pkgs)
	for _, variant := range []struct {
		name    string
		session *WorkspaceSession
	}{{"fresh", nil}, {"session", &WorkspaceSession{}}} {
		b.Run(variant.name, func(b *testing.B) {
			cfg.CacheDir = b.TempDir()
			write := func(i int) {
				src := fmt.Sprintf("package %s\n\nfunc solidlintBenchmarkEdit() int { return %d }\n", name, i)
				if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
					b.Fatal(err)
				}
			}
			load := func(s *WorkspaceSession) []*packageFiles {
				loaded, warnings, err := s.Load([]string{root}, cfg, plan, nil)
				if err != nil || len(warnings) != 0 {
					b.Fatalf("load: %v, %v", err, warnings)
				}
				return loaded
			}
			write(0)
			warm := load(variant.session)
			initial := copyPackageRecords(warm)
			RunPlan(warm, cfg, plan)
			b.ReportAllocs()
			var issues []Issue
			var last []*packageFiles
			i := 0
			for b.Loop() {
				i++
				write(i)
				last = load(variant.session)
				if err := ValidateSuppressions(last); err != nil {
					b.Fatal(err)
				}
				issues, _ = RunPlan(last, cfg, plan)
			}
			reused := 0
			for j, pkg := range last {
				if pkg.info == initial[j].info {
					reused++
				}
			}
			b.ReportMetric(float64(reused), "reused-pkgs/op")
			cfg.CacheEnabled = false
			fresh, _ := RunPlan(load(nil), cfg, plan)
			if !reflect.DeepEqual(fresh, issues) {
				b.Fatalf("last scan differed from a fresh uncached scan (%d vs %d findings)", len(issues), len(fresh))
			}
			cfg.CacheEnabled = true
		})
	}
}

func benchmarkSessionLeaf(b *testing.B, pkgs []*packageFiles) (string, string) {
	b.Helper()
	imported := map[string]bool{}
	for _, pkg := range pkgs {
		for _, path := range pkg.imports {
			imported[path] = true
		}
	}
	for _, pkg := range pkgs {
		if imported[pkg.pkgPath] {
			continue
		}
		f, err := os.CreateTemp(pkg.dir, "solidlint_bench_*.go")
		if err != nil {
			b.Fatal(err)
		}
		path := f.Name()
		b.Cleanup(func() {
			if err := os.Remove(path); err != nil {
				b.Error(err)
			}
		})
		if err := f.Close(); err != nil {
			b.Fatal(err)
		}
		return path, pkg.pkgName
	}
	b.Fatal("module contains no leaf package")
	return "", ""
}

func benchmarkSessionModule(b *testing.B) string {
	b.Helper()
	root := b.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.org/session\n\ngo 1.22\n"), 0o600); err != nil {
		b.Fatal(err)
	}
	for i := range 24 {
		dir := filepath.Join(root, fmt.Sprintf("service%d", i))
		if err := os.Mkdir(dir, 0o700); err != nil {
			b.Fatal(err)
		}
		src := "package service\n\nimport \"io\"\n\nfunc Serve(w io.Writer) error { _, err := w.Write(nil); return err }\n"
		if err := os.WriteFile(filepath.Join(dir, "service.go"), []byte(src), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	return root
}
