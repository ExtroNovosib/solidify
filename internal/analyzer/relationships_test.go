package analyzer

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func relationshipFixture(t *testing.T, files map[string]string, cfg Config) (RelationshipIndex, []Issue) {
	t.Helper()
	dir := t.TempDir()
	writeModuleFixture(t, dir, files)
	pkgs, _, err := LoadWorkspace([]string{dir + "/..."}, false, cfg.AnalysisMode)
	if err != nil {
		t.Fatal(err)
	}
	issues := Run(pkgs, cfg, allRulesEnabled())
	idx := AnalyzeRelationships(pkgs, cfg, issues, ExecutionStats{})
	encoded, err := json.Marshal(idx)
	if err != nil || strings.Contains(string(encoded), dir) || strings.Contains(string(encoded), ":null") {
		t.Fatalf("nonportable or invalid index %s, %v", encoded, err)
	}
	return idx, issues
}

func TestRelationshipFixtureAndWarmCache(t *testing.T) {
	cfg := DefaultConfig()
	cfg.CacheEnabled = true
	cfg.CacheDir = t.TempDir()
	plan, err := NewExecutionPlan(cfg, allRulesEnabled(), SurfaceCLI)
	if err != nil {
		t.Fatal(err)
	}
	scan := func() (RelationshipIndex, ExecutionStats) {
		pkgs, _, loadErr := LoadWorkspace([]string{testdataDir(t, "violations")}, false, "types")
		if loadErr != nil {
			t.Fatal(loadErr)
		}
		issues, stats := RunPlan(pkgs, cfg, plan)
		before, _ := json.Marshal(issues)
		idx := AnalyzeRelationships(pkgs, cfg, issues, stats)
		after, _ := json.Marshal(issues)
		if string(before) != string(after) {
			t.Fatal("canonical diagnostics changed")
		}
		return idx, stats
	}
	cold, _ := scan()
	warm, stats := scan()
	if !slices.ContainsFunc(stats.Groups, func(g GroupExecutionStats) bool { return g.CacheHits > 0 }) || !reflect.DeepEqual(cold, warm) {
		t.Fatalf("warm cache parity failed: %+v", stats.Groups)
	}
	for _, family := range []Rule{RuleSRP, RuleOCP, RuleDIP, RuleISP} {
		if !slices.ContainsFunc(cold.Groups, func(g FindingGroup) bool {
			return g.Family == family && len(g.Evidence) > 0 && len(g.Tests) > 0 && len(g.Exceptions) > 0 && len(g.Constraints) > 0 && len(g.Advice) > 0
		}) {
			t.Fatalf("no guidance for %s", family)
		}
	}
	for _, kind := range []string{"dispatch", "method", "wide-consumer"} {
		if !slices.ContainsFunc(cold.Risks, func(r RiskPath) bool { return r.Kind == kind }) {
			t.Fatalf("no %s risk in %v", kind, cold.Risks)
		}
	}
	part, err := warm.Select("interface", "Repository")
	if err != nil || len(part.Groups) != 1 || len(part.Groups[0].Fingerprints) != 3 || !strings.Contains(part.Groups[0].Advice, "Save") || !strings.Contains(part.Groups[0].Advice, "panic") {
		t.Fatalf("repository groups = %+v, %v", part.Groups, err)
	}
}

const relationshipSource = `package sample
type Repository interface { Save(string) error; Get(); Delete() }
type Reader struct{}
func (*Reader) Save(string) error { panic("no") }
func (*Reader) Delete() { panic("no") }
func (*Reader) Get() {}
type Writer struct{}
func (Writer) Save(string) error { return nil }
func (Writer) Delete() {}
func (Writer) Get() {}
func Use(r Repository) error { return r.Save("x") }
`

func TestRelationshipPathsAndNarrowContract(t *testing.T) {
	cfg := DefaultConfig()
	cfg.CacheEnabled = false
	base, issues := relationshipFixture(t, map[string]string{"source.go": relationshipSource}, cfg)
	if len(issues) != 3 || len(base.Groups) != 1 {
		t.Fatalf("issues %v, groups %v", issues, base.Groups)
	}
	narrow := strings.Replace(relationshipSource, "func Use(r Repository)", "type Saver interface { Save(string) error }; func Use(r Saver)", 1)
	changed, _ := relationshipFixture(t, map[string]string{"source.go": narrow}, cfg)
	if len(changed.Groups) != 1 || len(changed.Groups[0].Fingerprints) != 2 || base.Groups[0].Key != changed.Groups[0].Key || !strings.Contains(changed.Groups[0].Advice, "panic") {
		t.Fatalf("narrow groups = %+v", changed.Groups)
	}
	narrow += `
 type Alias = Reader
 type Embedded[T any] struct{ *Alias }
 `
	_, beforeIssues := relationshipFixture(t, map[string]string{"source.go": narrow}, cfg)
	extra := `
 func Try() error { return Use(Embedded[int]{&Reader{}}) }
 func Good() error { return Use(Writer{}) }
 type Other struct{}
 func (Other) Save(string) error {panic("unrelated")}
 `
	caller, newIssues := relationshipFixture(t, map[string]string{"source.go": narrow + extra}, cfg)
	moved, _ := relationshipFixture(t, map[string]string{"source.go": "\n\n" + narrow + extra}, cfg)
	if issueSignatures(beforeIssues) != issueSignatures(newIssues) || len(caller.Risks) != 1 || len(moved.Risks) != 1 {
		t.Fatalf("issues %v, risks %v, moved %v", newIssues, caller.Risks, moved.Risks)
	}
	path := caller.Risks[0]
	if path.Key != moved.Risks[0].Key || path.Kind != "stub-call" || !strings.Contains(path.Summary, "Try") || !strings.Contains(path.Summary, "Reader.Save") || len(path.Evidence) != 3 || path.Evidence[0].Line+2 != moved.Risks[0].Evidence[0].Line {
		t.Fatalf("path %v moved %v", path, moved.Risks)
	}
}

func TestRelationshipContextAcrossPackages(t *testing.T) {
	cfg := DefaultConfig()
	cfg.CacheEnabled = false
	cfg.ExcludedFiles = []string{"repo/skip.go"}
	files := map[string]string{
		"repo/api.go":   relationshipSource,
		"repo/skip.go":  "package sample; type Excluded struct{}",
		"repo/gen.go":   "// Code generated by sample. DO NOT EDIT.\npackage sample; type Generated struct{}",
		"second/api.go": "package second; type Repository interface { Ping() }",
		"main.go": `package main
 import repo "tempmod/repo"
 type Service struct{ Store repo.Repository }
 func NewService(r repo.Repository)*Service{return &Service{Store:r}}
 func main(){_ = NewService(repo.Writer{}); _ = repo.Use(&repo.Reader{})}`,
	}
	idx, _ := relationshipFixture(t, files, cfg)
	if _, err := idx.Select("interface", "Repository"); err == nil || !strings.Contains(err.Error(), "tempmod/second.Repository") {
		t.Fatalf("ambiguity = %v", err)
	}
	for _, missing := range []string{"Generated", "Excluded"} {
		if _, err := idx.Select("symbol", missing); err == nil {
			t.Fatalf("%s leaked", missing)
		}
	}
	part, err := idx.Select("interface", "repo.Repository")
	if err != nil || len(part.Symbols) != 1 || len(part.Symbols[0].Signatures) != 1 || !slices.Contains(part.Symbols[0].Implementations, "*tempmod/repo.Reader") || !slices.ContainsFunc(part.Risks, func(r RiskPath) bool { return r.Kind == "stub-call" }) {
		t.Fatalf("repository context %v, %v", part, err)
	}
	ctor, err := idx.Select("constructor", "NewService")
	if err != nil || !slices.ContainsFunc(ctor.Symbols[0].Evidence, func(s RelationshipSite) bool { return s.Kind == "composition root" }) {
		t.Fatalf("constructor %v, %v", ctor, err)
	}
}

func TestRelationshipSyntaxAndClean(t *testing.T) {
	cfg := DefaultConfig()
	cfg.CacheEnabled = false
	cfg.AnalysisMode = "syntax"
	idx, _ := relationshipFixture(t, map[string]string{"x.go": "package sample; type Wide interface{A();B();C();D();E();F();G();H();I();J();K();L()}"}, cfg)
	if len(idx.Groups) != 1 || len(idx.Groups[0].Uncertainty) == 0 || len(idx.Risks) > 0 || !strings.Contains(strings.Join(idx.Limitations, " "), "Incomplete types") {
		t.Fatalf("syntax = %+v", idx)
	}
	cfg.AnalysisMode = "types"
	clean, _ := relationshipFixture(t, map[string]string{"x.go": "package sample; type Counter struct{ n int };func(c *Counter) Add(){c.n++}; func(c Counter) Read() int{return c.n}"}, cfg)
	if len(clean.Groups) != 0 || len(clean.Risks) != 0 {
		t.Fatalf("clean results %+v", clean)
	}
}

func TestRelationshipLSPAndConstruction(t *testing.T) {
	cfg := DefaultConfig()
	cfg.CacheEnabled = false
	idx, _ := relationshipFixture(t, map[string]string{"mailer/mail.go": `package mailer; type Mailer struct{};func(*Mailer) Send(){}`, "api.go": `package sample
import ("errors"; "tempmod/mailer")
type Reader struct{}
func (Reader) Read([]byte)(int,error){return 0,errors.New("EOF")}
type Service struct{ m *mailer.Mailer }
func (s *Service) Process(){s.m.Send()}
func NewService(m *mailer.Mailer)*Service{return &Service{m}}
func Bypass()*Service{return &Service{}}
`}, cfg)
	if !slices.ContainsFunc(idx.Groups, func(g FindingGroup) bool {
		return g.Family == RuleLSP && strings.Contains(g.Summary, "io.Reader") && strings.Contains(g.Tests[0], "EOF")
	}) {
		t.Fatalf("missing Reader probe: %+v", idx.Groups)
	}
	if !slices.ContainsFunc(idx.Risks, func(r RiskPath) bool { return r.Kind == "constructor-bypass" && strings.Contains(r.Summary, "Bypass") }) {
		t.Fatalf("missing bypass path: %+v", idx.Risks)
	}
}

func TestRelationshipOverlappingContractsAndIntentionalAdapter(t *testing.T) {
	cfg := DefaultConfig()
	cfg.CacheEnabled = false
	source := strings.Replace(relationshipSource, "package sample", "package sample\nimport \"errors\"", 1)
	source = strings.Replace(source, `panic("no")`, "return errors.ErrUnsupported", 1) + `
 type Storage interface{ Repository }
 func OtherConsumer(r Storage)error{return r.Save("x")}
 func NarrowConsumer(r Repository)error{return r.Save("x")}
 `
	idx, _ := relationshipFixture(t, map[string]string{"adapter.go": source}, cfg)
	if len(idx.Groups) != 2 {
		t.Fatalf("expected two distinct investigations, got %+v", idx.Groups)
	}
	for _, g := range idx.Groups {
		if !strings.Contains(g.Exceptions[0], "adapter") || !strings.Contains(g.Advice, "ErrUnsupported") {
			t.Fatalf("missing intentional adapter guidance %v", g)
		}
	}
	if !slices.ContainsFunc(idx.Groups[0].Fingerprints, func(fp string) bool { return slices.Contains(idx.Groups[1].Fingerprints, fp) }) {
		t.Fatal("missing shared stub fingerprint")
	}
	if len(idx.Risks) != 3 {
		t.Fatalf("expected one path per consumer, got %v", idx.Risks)
	}
}

func TestRelationshipCohesionAndSkippedCoverage(t *testing.T) {
	cfg := DefaultConfig()
	cfg.CacheEnabled = false
	cfg.MaxMethodsPerType = 1
	cfg.MaxExportedMethods = 1
	cfg.MaxFieldsPerType = 1
	cfg.MinLargeTypeSignals = 1
	source := `package sample
 type Counter struct{ n int; dirty bool }
 func(c *Counter) Add(){c.n++; c.dirty=true}
 func(c *Counter) Reset(){c.n=0; c.dirty=false}
 func(c *Counter) Value()int{return c.n}
 `
	idx, _ := relationshipFixture(t, map[string]string{"counter.go": source}, cfg)
	part, err := idx.Select("symbol", "Counter")
	if err != nil || len(part.Groups) != 0 || len(part.Symbols[0].Clusters) != 1 || !slices.ContainsFunc(part.Symbols[0].Evidence, func(s RelationshipSite) bool { return s.Kind == "mutation" }) {
		t.Fatalf("missing cohesive state evidence %+v, %v", part, err)
	}
	// A separately enabled SRP signal on a cohesive type must not turn
	// one connected component into an extraction recommendation.
	g := FindingGroup{Family: RuleSRP, Summary: "Counter"}
	g.guidance(&relationshipDecl{SymbolContext: part.Symbols[0]}, nil)
	if strings.Contains(g.Advice, "extracting") || !strings.Contains(g.Exceptions[0], "cohesive") {
		t.Fatalf("unjustified split: %+v", g)
	}
	skipped := AnalyzeRelationships(nil, cfg, nil, ExecutionStats{Packages: []PackageAnalysisStats{{Package: "tempmod/other", SkippedLocal: true}}})
	if !strings.Contains(strings.Join(skipped.Limitations, " "), "tempmod/other") {
		t.Fatal("missing skipped package warning")
	}
}

func TestRelationshipUnresolvedCalls(t *testing.T) {
	cfg := DefaultConfig()
	cfg.CacheEnabled = false
	idx, _ := relationshipFixture(t, map[string]string{"x.go": relationshipSource + `
 func Reassigned(r Repository) error { r=Writer{};return r.Save("x") }
 func Call() { _=Reassigned(&Reader{}); f:=Use;f=Reassigned;_=f(&Reader{}) }
 `}, cfg)
	if slices.ContainsFunc(idx.Risks, func(r RiskPath) bool { return r.Kind == "stub-call" }) || !strings.Contains(strings.Join(idx.Limitations, " "), "Indirect calls") {
		t.Fatalf("ambiguous path was treated as direct: %+v", idx)
	}
}

func TestRelationshipDistinctModules(t *testing.T) {
	dir := t.TempDir()
	writeModuleFixture(t, dir, map[string]string{
		"go.work":       "go 1.22\nuse (\n ./a\n ./b\n)\n",
		"a/go.mod":      "module example.org/a\ngo 1.22\n",
		"b/go.mod":      "module example.org/b\ngo 1.22\n",
		"a/repo/api.go": relationshipSource,
		"b/repo/api.go": relationshipSource,
	})
	t.Setenv("GOWORK", filepath.Join(dir, "go.work"))
	pkgs, _, err := LoadWorkspace([]string{filepath.Join(dir, "a", "repo"), filepath.Join(dir, "b", "repo")}, false, "types")
	if err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.CacheEnabled = false
	idx := AnalyzeRelationships(pkgs, cfg, Run(pkgs, cfg, allRulesEnabled()), ExecutionStats{})
	if len(idx.Groups) != 2 || idx.Groups[0].Key == idx.Groups[1].Key {
		t.Fatalf("module groups %v", idx.Groups)
	}
	for _, g := range idx.Groups {
		if len(g.Fingerprints) != 3 {
			t.Fatalf("module leaked another contract's findings %+v", g)
		}
	}
	if _, err = idx.Select("interface", "repo.Repository"); err == nil {
		t.Fatal("ambiguous package suffix was accepted")
	}
}

func TestRelationshipForwardedStubs(t *testing.T) {
	const extra = `
 func NewReader() Repository { return &Reader{} }
 func Forward(a,b Repository) error { alias:=b; return Use(alias) }
 func Wrapper(r Repository) error { return Forward(Writer{},r) }
 func Loop(r Repository) error { if false {return Loop(r)}; return Wrapper(r) }
 func Ambiguous(r Repository) error { r=Writer{};return Wrapper(r) }
 `
	for _, tc := range []struct {
		source string
		want   int
	}{
		{"Loop(&Reader{})", 6},
		{"f:=Wrapper; f(&Reader{})", 5},
		{"Wrapper(NewReader())", 6},
		{"var r Repository = &Reader{}; Wrapper(r)", 5},
		{"Forward(&Reader{},Writer{})", 0},
		{"Loop(Writer{})", 0},
		{"Ambiguous(&Reader{})", 0},
		{"var r Repository = &Reader{}; r=Writer{}; Wrapper(r)", 0},
	} {
		idx, _ := relationshipFixture(t, map[string]string{"x.go": relationshipSource + extra + "func Run(){" + tc.source + "}"}, DefaultConfig())
		var paths []RiskPath
		for _, r := range idx.Risks {
			if r.Kind == "stub-call" {
				paths = append(paths, r)
			}
		}
		if tc.want == 0 && len(paths) != 0 || tc.want > 0 && (len(paths) != 1 || len(paths[0].Evidence) != tc.want || !strings.Contains(paths[0].Summary, "Forward")) {
			t.Errorf("%s: %v", tc.source, paths)
		}
	}
}
