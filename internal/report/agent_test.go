package report

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v5"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

func sampleReview(t *testing.T) AgentReview {
	t.Helper()
	r := AgentReview{
		ToolVersion: "test", PolicyDigest: strings.Repeat("a", 64), BuildDigest: strings.Repeat("b", 64),
		Profile: analyzer.ProfileStable, Analysis: "types", FailLevel: analyzer.SeverityWarning, Scope: "full",
		Targets: []string{"./..."}, Modules: map[string]string{"a/pkg": "a", "b/pkg": "b"},
		Stats:   analyzer.ExecutionStats{PlanIdentity: "example", SelectedChecks: []analyzer.CheckID{analyzer.CheckISPFatInterface}, CheckCoverage: []analyzer.CheckCoverageStats{{Check: analyzer.CheckISPFatInterface, Status: "complete", Reason: "types available"}}},
		Totals:  AgentTotals{BeforeSuppression: 2, AfterSuppression: 2, AfterExclusions: 2, AfterBaseline: 2},
		Details: map[string]AgentDetail{},
	}
	var issues []analyzer.Issue
	for _, pkg := range []string{"a/pkg", "b/pkg"} {
		i := analyzer.Issue{Check: analyzer.CheckISPFatInterface, Rule: analyzer.RuleISP, Severity: analyzer.SeverityWarning, Subject: pkg + ".Port", Identity: "type=Port", Message: "wide", Evidence: "methods=10"}
		i.Pos.Filename, i.Pos.Line, i.Pos.Column = "pkg/port.go", 3, 6
		issues = append(issues, i)
		r.Stats.Packages = append(r.Stats.Packages, analyzer.PackageAnalysisStats{Package: pkg, TypeComplete: true})
		r.Details[i.Fingerprint()] = AgentDetail{Package: pkg, Remediation: "narrow", Exception: "intentional protocol", ExtractionCandidates: []analyzer.SymbolGroup{{Label: "role", Symbols: []string{"Save"}}}}
	}
	var b bytes.Buffer
	if err := WriteAgentReview(&b, r, issues, analyzer.ReviewWorkspace{}); err != nil {
		t.Fatal(err)
	}
	loaded, err := ReadAgentReview(&b)
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

func TestAgentJSONSchema(t *testing.T) {
	r := sampleReview(t)
	dir := filepath.Join(repositoryRoot(t), "schemas")
	compiler := jsonschema.NewCompiler()
	const result = "solidlint-result-v3.schema.json"
	v3, err := os.ReadFile(filepath.Join(dir, result))
	if err != nil {
		t.Fatal(err)
	}
	if err = compiler.AddResource("https://github.com/ExtroNovosib/solidify/schemas/"+result, bytes.NewReader(v3)); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile(filepath.Join(dir, "solidlint-agent-v1.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err = json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	if err = schema.Validate(document); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"schemaVersion", "stats", "details", "findings", "fingerprintVersion", "capabilities", "kind", "targets", "modules", "totals"} {
		saved := document[key]
		delete(document, key)
		if schema.Validate(document) == nil {
			t.Errorf("missing %s accepted", key)
		}
		document[key] = saved
	}
}

func TestAgentJSONInvalid(t *testing.T) {
	for name, change := range map[string]func(*AgentReview){
		"no coverage":      func(r *AgentReview) { r.Stats.CheckCoverage = nil },
		"bad profile":      func(r *AgentReview) { r.Profile = "preview" },
		"missing revision": func(r *AgentReview) { r.Scope = "new-from" },
		"invalid mode":     func(r *AgentReview) { r.Analysis = "none" },
		"version":          func(r *AgentReview) { r.SchemaVersion++ },
		"snapshot":         func(r *AgentReview) { r.Kind = "snapshot" },
		"duplicate":        func(r *AgentReview) { r.Findings[1] = r.Findings[0] },
		"bad handle":       func(r *AgentReview) { r.Findings[0].Fingerprint = "no" },
		"guidance":         func(r *AgentReview) { delete(r.Details, r.Findings[0].Fingerprint) },
		"location":         func(r *AgentReview) { r.Findings[0].Line = 0 },
		"counts":           func(r *AgentReview) { r.Totals.Visible++ },
		"policy":           func(r *AgentReview) { r.PolicyDigest = "" },
	} {
		r := sampleReview(t)
		change(&r)
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = ReadAgentReview(bytes.NewReader(b)); err == nil {
			t.Error("accepted invalid " + name)
		}
	}
	r := sampleReview(t)
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"", strings.Replace(string(b), `"fail":false,`, "", 1), strings.Replace(string(b), `"tests":false,`, "", 1), string(b[:len(b)-1]), string(b) + "{}", string(b) + "!", `{"bad":1,` + string(b[1:])} {
		if _, err = ReadAgentReview(strings.NewReader(s)); err == nil {
			t.Error("accepted corrupt data")
		}
	}
}

func TestAgentLookupCollision(t *testing.T) {
	r := sampleReview(t)
	fp := r.Findings[0].Fingerprint
	r.Findings[1].Fingerprint = fp[:8] + strings.Repeat("a", 56)
	if _, err := r.Lookup(fp[:8]); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatal(err)
	}
	if i, err := r.Lookup(strings.ToUpper(fp)); err != nil || i != 0 {
		t.Fatal(i, err)
	}
}
