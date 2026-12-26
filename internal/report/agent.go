package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

// AgentReview is a filtered review, never a baseline or verification snapshot.
// Findings share the v3 representation so report-only details cannot alter IDs.
type AgentReview struct {
	Groups             []analyzer.FindingGroup `json:"groups,omitempty"`
	SchemaVersion      int                     `json:"schemaVersion"`
	FingerprintVersion int                     `json:"fingerprintVersion"`
	Kind               string                  `json:"kind"`
	Capabilities       []string                `json:"capabilities"`
	ToolVersion        string                  `json:"toolVersion"`
	PolicyDigest       string                  `json:"policyDigest"`
	BuildDigest        string                  `json:"buildDigest"`
	Profile            analyzer.Profile        `json:"profile"`
	Analysis           string                  `json:"analysis"`
	Tests              bool                    `json:"tests"`
	Fail               bool                    `json:"fail"`
	FailLevel          analyzer.Severity       `json:"failLevel"`
	Scope              string                  `json:"scope"`
	Revision           string                  `json:"revision,omitempty"`
	Targets            []string                `json:"targets"`
	Modules            map[string]string       `json:"modules"`
	Stats              analyzer.ExecutionStats `json:"stats"`
	Totals             AgentTotals             `json:"totals"`
	Findings           []jsonIssue             `json:"findings"`
	Details            map[string]AgentDetail  `json:"details"`
}

// AgentTotals counts the surviving findings at each stage of the same scan.
type AgentTotals struct {
	BeforeSuppression int `json:"beforeSuppression"`
	AfterSuppression  int `json:"afterSuppression"`
	AfterExclusions   int `json:"afterExclusions"`
	AfterBaseline     int `json:"afterBaseline"`
	Visible           int `json:"visible"`
}

type AgentDetail struct {
	Package              string                 `json:"package"`
	Remediation          string                 `json:"remediation"`
	Exception            string                 `json:"exception"`
	ExtractionCandidates []analyzer.SymbolGroup `json:"extractionCandidates,omitempty"`
}

func WriteAgentReview(w io.Writer, review AgentReview, issues []analyzer.Issue, workspace analyzer.ReviewWorkspace) error {
	ready, err := BuildAgentReview(review, issues, workspace)
	if err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(ready)
}

func BuildAgentReview(review AgentReview, issues []analyzer.Issue, workspace analyzer.ReviewWorkspace) (AgentReview, error) {
	findings, err := canonicalFindings(issues)
	if err != nil {
		return AgentReview{}, err
	}
	review.SchemaVersion, review.FingerprintVersion = 1, 4
	review.Kind = "review"
	review.Capabilities = []string{"explain"}
	for i := range findings {
		findings[i].File = workspace.Path(findings[i].File)
		for j := range findings[i].Related {
			r := &findings[i].Related[j]
			r.File = workspace.Path(r.File)
		}
	}
	review.Findings = findings
	review.Totals.Visible = len(findings)
	if err = review.validate(); err != nil {
		return AgentReview{}, err
	}
	return review, nil
}

func ReadAgentReview(r io.Reader) (AgentReview, error) {
	// A missing boolean cannot be distinguished from an explicit false once
	// decoded into the public value type.
	var wire struct {
		AgentReview
		Fail  *bool `json:"fail"`
		Tests *bool `json:"tests"`
	}
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil {
		return AgentReview{}, fmt.Errorf("invalid agent report: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return AgentReview{}, errors.New("unexpected data after agent report")
	}
	if wire.Fail == nil || wire.Tests == nil {
		return AgentReview{}, errors.New("invalid agent report: missing fail or tests flag")
	}
	review := wire.AgentReview
	review.Fail, review.Tests = *wire.Fail, *wire.Tests
	if err := review.validate(); err != nil {
		return AgentReview{}, err
	}
	return review, nil
}

func (r AgentReview) validate() error {
	if r.SchemaVersion != 1 || r.FingerprintVersion != 4 || r.Kind != "review" || len(r.Capabilities) != 1 || r.Capabilities[0] != "explain" {
		return errors.New("unsupported agent report: expected review v1 with fingerprint v4 and explain capability")
	}
	if !r.validMetadata() {
		return errors.New("invalid agent report: missing or invalid scan metadata")
	}
	t := r.Totals
	if t.BeforeSuppression < t.AfterSuppression || t.AfterSuppression < t.AfterExclusions || t.AfterExclusions < t.AfterBaseline || t.AfterBaseline < t.Visible || t.Visible != len(r.Findings) || r.Findings == nil || r.Details == nil {
		return errors.New("invalid agent report: inconsistent finding counts")
	}
	seen := make(map[string]bool, len(r.Findings))
	for _, f := range r.Findings {
		if !f.validForReview() {
			return errors.New("invalid agent report: malformed v3 finding")
		}
		if seen[f.Fingerprint] {
			return fmt.Errorf("duplicate fingerprint %s in agent report", f.Fingerprint)
		}
		seen[f.Fingerprint] = true
		d := r.Details[f.Fingerprint]
		if _, ok := r.Modules[d.Package]; !ok || d.Package == "" || d.Remediation == "" || d.Exception == "" {
			return fmt.Errorf("missing package or guidance for %s", f.Fingerprint)
		}
	}
	if len(seen) != len(r.Details) {
		return errors.New("orphaned details in agent report")
	}
	for _, group := range r.Groups {
		if group.Key == "" || group.Summary == "" || len(group.Fingerprints) == 0 {
			return errors.New("invalid relationship group in agent report")
		}
		for _, fp := range group.Fingerprints {
			if !seen[fp] {
				return errors.New("relationship references an unknown finding")
			}
		}
	}
	return nil
}

func (r AgentReview) validMetadata() bool {
	if r.ToolVersion == "" || !digest(r.PolicyDigest) || !digest(r.BuildDigest) || len(r.Targets) == 0 || slices.Contains(r.Targets, "") || r.Modules == nil || r.Stats.PlanIdentity == "" || len(r.Stats.CheckCoverage) == 0 {
		return false
	}
	for _, pkg := range r.Stats.Packages {
		if _, ok := r.Modules[pkg.Package]; !ok || pkg.Package == "" {
			return false
		}
	}
	for _, c := range r.Stats.CheckCoverage {
		if c.Check == "" || c.Status == "" || c.Reason == "" {
			return false
		}
	}
	return slices.Contains([]string{"full", "changed-from", "new-from", "full-fallback"}, r.Scope) &&
		(r.Scope == "full") == (r.Revision == "") &&
		slices.Contains([]string{"stable", "calibration", "all"}, string(r.Profile)) &&
		slices.Contains([]string{"auto", "syntax", "types"}, r.Analysis) && validReviewSeverity(string(r.FailLevel))
}

func validReviewSeverity(s string) bool { return s == "note" || s == "warning" || s == "error" }

func (f jsonIssue) validForReview() bool {
	if !digest(f.Fingerprint) || f.SchemaVersion != 3 || f.FingerprintVersion != 4 || f.Subject == "" || f.Identity == "" || f.Message == "" || f.Evidence == "" || f.File == "" || f.Line < 1 || f.Column < 1 {
		return false
	}
	for _, related := range f.Related {
		if related.File == "" || related.Line < 1 || related.Column < 1 {
			return false
		}
	}
	return slices.Contains([]string{"SOLID-S", "SOLID-O", "SOLID-L", "SOLID-I", "SOLID-D"}, f.Rule) &&
		strings.HasPrefix(f.ID, f.Rule+"/") && len(f.ID) > len(f.Rule)+1 &&
		validReviewSeverity(f.Severity) && (f.Maturity == analyzer.MaturityStable || f.Maturity == analyzer.MaturityExperimental)
}

func digest(s string) bool { return len(s) == 64 && strings.Trim(s, "0123456789abcdef") == "" }

// Lookup uses only the saved evidence, including for reports from another checkout.
func (r AgentReview) Lookup(prefix string) (int, error) {
	prefix = strings.ToLower(prefix)
	if len(prefix) < 8 || len(prefix) > 64 || strings.Trim(prefix, "0123456789abcdef") != "" {
		return 0, errors.New("expected an 8–64 digit hexadecimal fingerprint prefix")
	}
	found := -1
	for i, f := range r.Findings {
		if strings.HasPrefix(f.Fingerprint, prefix) {
			if found >= 0 {
				return 0, errors.New("ambiguous fingerprint prefix, use more digits")
			}
			found = i
		}
	}
	if found < 0 {
		return 0, errors.New("fingerprint not found in this report, check the selected scope and filters")
	}
	return found, nil
}

func (r AgentReview) Related(fp string) []analyzer.FindingGroup {
	groups := []analyzer.FindingGroup{}
	for _, g := range r.Groups {
		if slices.Contains(g.Fingerprints, fp) {
			groups = append(groups, g)
		}
	}
	return groups
}
