package analyzer

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const dependencySource = relationshipSource + `
type publisher struct { store Repository }
func (p publisher) send() error { return Use(p.store) }
func (p publisher) direct() error { return p.store.Save("direct") }
func (p *publisher) delegate() error { return p.send() }
type outer struct { publisher }
type container struct { pub *publisher }
func (c container) send() error { return c.pub.delegate() }
type override struct { *Reader }
func (override) Save(string) error {return nil}
type promoted struct { Repository }
type delegate struct { Repository }
func (d delegate) Save(x string) error {return d.Repository.Save(x)}
type sender interface { send() error }
func wrap(r Repository) sender { p := &publisher{store:r}; return p }
func factory(r Repository) (Repository, sender) { return Writer{}, wrap(r) }
func invoke(f func() error) error { return f() }
func unused(f func() error) {}
func either(ok bool) Repository { if ok { return &Reader{} }; return Writer{} }
`

func TestDependencyDispatch(t *testing.T) {
	for _, tc := range []struct{ body, strength string }{
		{"publisher{store:&Reader{}}.send()", "observed"},
		{"Use(override{&Reader{}})", ""},
		{"Use(delegate{&Reader{}})", "observed"},
		{"promoted{&Reader{}}.Save(\"test\")", "observed"},
		{"Use(promoted{&Reader{}})", "observed"},
		{"Use(promoted{Writer{}})", ""},
		{"p:=new(publisher); alias:=p; alias.store=&Reader{}; p.send()", "observed"},
		{"p:=&publisher{&Reader{}}; f:=p.send; p.store=Writer{}; f()", "observed"},
		{"p:=&publisher{&Reader{}}; f:=p.delegate; p.store=Writer{}; f()", ""},
		{"if ok {p:=publisher{&Reader{}}; p.send()}", "observed"},
		{"publisher{&Reader{}}.direct()", "observed"},
		{"var p publisher; p.store = &Reader{}; alias:=p; alias.send()", "observed"},
		{"p:=publisher{&Reader{}}; ptr:=&p; ptr.delegate()", "observed"},
		{"container{&publisher{&Reader{}}}.send()", "observed"},
		{"outer{publisher{&Reader{}}}.send()", "observed"},
		{"o:=outer{}; o.store=&Reader{}; o.send()", "observed"},
		{"_,s:=factory(&Reader{}); s.send()", "observed"},
		{"f:=publisher{&Reader{}}.send; invoke(f)", "observed"},
		{"r:=Repository(&Reader{}); f:=r.Save; f(\"x\")", "observed"},
		{"p:=publisher{&Reader{}}; invoke(func() error {return p.send()})", "observed"},
		{"p:=publisher{&Reader{}}; invoke(p.send)", "observed"},
		{"f:=publisher.send; f(publisher{&Reader{}})", "observed"},
		{"bad:=publisher{&Reader{}}; good:=publisher{Writer{}}; _=bad; good.send()", ""},
		{"r,_:=factory(&Reader{}); Use(r)", ""},
		{"p:=publisher{&Reader{}}; unused(p.send); unused(func() error{return p.send()})", ""},
		{"p:=publisher{&Reader{}}; p.store=Writer{}; p.send()", ""},
		{"a:=publisher{&Reader{}}; b:=a; b.store=Writer{}; b.send()", ""},
		{"p:=publisher{&Reader{}}; alias:=&p; alias.store=Writer{}; p.send()", ""},
		{"a:=publisher{&Reader{}}; b:=a; b.store=Writer{}; a.send()", "observed"},
		{"p:=publisher{Writer{}}; if ok { p.store=&Reader{} }; p.send()", "possible"},
		{"Use(either(ok))", "possible"},
	} {
		t.Run(tc.body, func(t *testing.T) {
			source := dependencySource + "func Run(ok bool){" + tc.body + "}"
			idx, _ := relationshipFixture(t, map[string]string{"x.go": source}, DefaultConfig())
			paths := dependencyRisks(idx)
			if tc.strength == "observed" {
				if len(paths) != 1 || !strings.Contains(paths[0].Summary, "Reader.Save") || !strings.Contains(paths[0].Summary, "Run") {
					t.Fatalf("risks %+v", paths)
				}
			} else if len(paths) > 0 {
				t.Fatalf("invented observed path: %+v", paths)
			}
			if hasFlowSite(idx, "Run", "possible") != (tc.strength == "possible") {
				t.Fatalf("unexpected uncertainty for %s", tc.body)
			}
		})
	}
}

func dependencyRisks(idx RelationshipIndex) []RiskPath {
	var out []RiskPath
	for _, risk := range idx.Risks {
		if risk.Kind == "stub-call" {
			out = append(out, risk)
		}
	}
	return out
}

func hasFlowSite(idx RelationshipIndex, name, kind string) bool {
	for _, s := range idx.Symbols {
		if s.Name == name && slices.ContainsFunc(s.Evidence, func(e RelationshipSite) bool { return e.Kind == kind }) {
			return true
		}
	}
	return false
}

func TestDependencyBounds(t *testing.T) {
	src := relationshipSource + "func F0(r Repository){Use(r)}\n"
	for i := 1; i < 10; i++ {
		src += fmt.Sprintf("func F%d(r Repository){F%d(r)}\n", i, i-1)
	}
	src += "func Run(){F9(&Reader{})}"
	idx, _ := relationshipFixture(t, map[string]string{"x.go": src}, DefaultConfig())
	if !hasFlowSite(idx, "Run", "truncated") || len(dependencyRisks(idx)) != 0 {
		t.Fatal(idx.Limitations)
	}
}

func TestDependencyCrossPackageAndFallback(t *testing.T) {
	files := map[string]string{
		"repo/api.go": relationshipSource,
		"publisher/publisher.go": `package publisher
import repo "tempmod/repo"
type Publisher struct { store repo.Repository }
func New(r repo.Repository) (*Publisher, error) { return &Publisher{store:r},nil }
func (p *Publisher) Send() error { return repo.Use(p.store) }`,
		"main.go": `package main
import (
 repo "tempmod/repo"
 "tempmod/publisher"
)
func main(){p,_:=publisher.New(&repo.Reader{}); p.Send()}`,
	}
	for _, mode := range []string{"types", "auto", "syntax", "incomplete"} {
		t.Run(mode, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.AnalysisMode = mode
			if mode == "incomplete" {
				cfg.AnalysisMode = "auto"
				files["main.go"] += "\nvar missing Undefined\n"
			}
			idx, _ := relationshipFixture(t, files, cfg)
			risks := dependencyRisks(idx)
			if mode == "syntax" || mode == "incomplete" {
				if len(risks) > 0 || !strings.Contains(strings.Join(idx.Limitations, " "), "Incomplete types") {
					t.Fatal(risks, idx.Limitations)
				}
				return
			}
			if len(risks) != 1 || !strings.Contains(risks[0].Summary, "publisher.New result 0") || !strings.Contains(risks[0].Summary, "repo.Reader.Save") {
				t.Fatal(risks)
			}
			if !slices.ContainsFunc(risks[0].Evidence, func(e RelationshipSite) bool { return e.Kind == "field" && e.Path == "tempmod/publisher/publisher.go" }) {
				t.Fatal(risks)
			}
		})
	}
}

func TestDependencyUncertaintyAndIdentity(t *testing.T) {
	const base = dependencySource + `
func loop(r Repository) {loop(r)}
func unrelated(i int) int {if i==0{return i}; return unrelated(i-1)}
func Run(call func(Repository)){call(&Reader{}); loop(&Reader{})}
`
	var previous RelationshipIndex
	for i := range 2 {
		idx, _ := relationshipFixture(t, map[string]string{"x.go": strings.Repeat("\n", i) + base}, DefaultConfig())
		if !hasFlowSite(idx, "Run", "possible") || !hasFlowSite(idx, "Run", "truncated") || hasFlowSite(idx, "unrelated", "truncated") {
			t.Fatal(idx.Limitations)
		}
		if len(dependencyRisks(idx)) != 0 {
			t.Fatal("unresolved call presented as observed")
		}
		if (len(DependencyFlowChanges(previous, idx)) == 0) != (i == 1) {
			t.Fatalf("delta %v", DependencyFlowChanges(previous, idx))
		}
		previous = idx
	}
}

func TestDependencyVisitBudget(t *testing.T) {
	d := &relationshipDecl{SymbolContext: SymbolContext{Qualified: "example.Run", Location: RelationshipSite{Path: "run.go", Line: 2, Column: 1}}}
	tr := &dependencyTrace{scan: &relationshipScan{}, remaining: 2}
	f := flowFrame{trace: tr, root: d, decl: d}
	if !f.visit() || f.visit() || f.visit() || tr.remaining != 0 || len(d.Evidence) != 1 || d.Evidence[0].Kind != "truncated" {
		t.Fatal(d.Evidence, tr.remaining)
	}
}
