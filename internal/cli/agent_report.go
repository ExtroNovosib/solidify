package cli

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
	"github.com/ExtroNovosib/solidify/internal/report"
)

func reviewScope(o checkOptions, warnings []string) string {
	switch {
	case o.newFrom != "":
		return "new-from"
	case o.changedFrom != "":
		for _, w := range warnings {
			if strings.HasPrefix(w, "changed-from:") {
				return "full-fallback"
			}
		}
		return "changed-from"
	default:
		return "full"
	}
}

var agentExecutableDigest = sync.OnceValues(func() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
})

func reviewDigests(p checkPolicy, dir string) (string, string, error) {
	binary, err := agentExecutableDigest()
	if err != nil {
		return "", "", err
	}
	var settings map[string]string
	if p.options.simulation != nil {
		settings = p.options.simulation.settings
	} else {
		settings, err = goBuildSettings(dir)
		if err != nil {
			return "", "", fmt.Errorf("read Go build settings: %w", err)
		}
	}
	// Cache location, diagnostics and the current binary do not define policy.
	cfg := p.config
	cfg.CacheDir, cfg.CacheEnabled, cfg.CacheDiagnostics, cfg.ToolVersion = "", false, false, ""
	policy, err := json.Marshal([]any{cfg, p.plan.Identity(), p.fileConfig.Severities, p.options.fail, p.options.failLevel})
	if err != nil {
		return "", "", err
	}
	build, err := json.Marshal([]any{binary, settings})
	if err != nil {
		return "", "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(policy)), fmt.Sprintf("%x", sha256.Sum256(build)), nil
}

func writeAgentReport(w io.Writer, p checkPolicy, result analysisResult, build BuildInfo) error {
	review, err := makeAgentReview(p, result, build)
	if err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(review)
}

func makeAgentReview(p checkPolicy, result analysisResult, build BuildInfo) (report.AgentReview, error) {
	policyID, buildID, err := reviewDigests(p, result.workspace.Dir)
	if err != nil {
		return report.AgentReview{}, err
	}
	o := p.options
	review := report.AgentReview{
		ToolVersion: cmp.Or(build.Version, "dev"), PolicyDigest: policyID, BuildDigest: buildID,
		Profile: p.config.Profile, Analysis: o.analysis, Tests: o.includeTests, Fail: o.fail, FailLevel: analyzer.Severity(o.failLevel),
		Scope: reviewScope(o, result.warnings), Revision: cmp.Or(o.newFrom, o.changedFrom),
		Modules: result.workspace.Modules, Stats: result.stats, Totals: result.totals,
		Details: make(map[string]report.AgentDetail, len(result.issues)),
	}
	review.Stats.Warnings = result.warnings
	for _, target := range o.paths {
		if o.capture {
			// A directory scan is recursive with or without the explicit /...
			// suffix. Resolve equivalent CLI and MCP roots to one portable name.
			if abs, e := filepath.Abs(strings.TrimSuffix(filepath.ToSlash(target), "/...")); e == nil {
				target = abs
			}
		}
		if filepath.IsAbs(target) {
			target = result.workspace.Path(target)
		}
		review.Targets = append(review.Targets, filepath.ToSlash(target))
	}
	for _, issue := range result.issues {
		meta, _ := analyzer.CheckMetadata(issue.Check)
		advice := describeCheck(meta)
		fp := issue.Fingerprint()
		review.Details[fp] = report.AgentDetail{Package: issue.PackagePath(), Remediation: advice.Remediation, Exception: advice.Exception, ExtractionCandidates: result.candidates[fp]}
	}
	for _, g := range result.index.Groups {
		g.Fingerprints = slices.DeleteFunc(slices.Clone(g.Fingerprints), func(key string) bool { _, ok := review.Details[key]; return !ok })
		if len(g.Fingerprints) > 0 {
			review.Groups = append(review.Groups, g)
		}
	}
	return report.BuildAgentReview(review, result.issues, result.workspace)
}

// Offline explanations never read a source location or rediscover policy.
// Quote untrusted saved strings before printing them on a terminal.
func explainAgentReport(prefix string, o checkOptions) int {
	file, err := os.Open(o.fromReport)
	if err != nil {
		return configUsageError(err.Error())
	}
	defer func() { _ = file.Close() }()
	review, err := report.ReadAgentReview(file)
	if err != nil {
		return configUsageError(err.Error())
	}
	i, err := review.Lookup(prefix)
	if err != nil {
		return configUsageError(err.Error())
	}
	f := review.Findings[i]
	d := review.Details[f.Fingerprint]
	module := review.Modules[d.Package]
	groups := review.Related(f.Fingerprint)
	if o.format == "json" {
		return encodeCommandJSON(agentExplanation(review, i))
	}
	fmt.Printf("%q:%d:%d [%q] %q\n", f.File, f.Line, f.Column, f.ID, f.Message)
	fmt.Printf("  %q · %s · package %q · module %q\n  Evidence: %q\n", f.Severity, f.Fingerprint, d.Package, module, f.Evidence)
	for _, m := range f.Metrics {
		fmt.Printf("  %q = %g", m.Name, m.Value)
		if m.Comparator != "" {
			fmt.Printf(" (condition %q %g)", m.Comparator, m.Threshold)
		}
		fmt.Println()
	}
	for _, r := range f.Related {
		fmt.Printf("  %q:%d:%d %q\n", r.File, r.Line, r.Column, r.Message)
	}
	for _, g := range d.ExtractionCandidates {
		fmt.Printf("  Possible extraction %q: %q\n", g.Label, g.Symbols)
	}
	for _, g := range groups {
		fmt.Printf("  Group %q: %q\n  Suggested change: %q\n  Symbols: %q\n  Signatures: %q\n  Constraints: %q\n  Exceptions: %q\n  Uncertainty: %q\n  Suggested tests: %q\n", g.Key, g.Summary, g.Advice, g.Symbols, g.Signatures, g.Constraints, g.Exceptions, g.Uncertainty, g.Tests)
		for _, site := range g.Evidence {
			fmt.Printf("    %q:%d:%d %q %q\n", site.Path, site.Line, site.Column, site.Kind, site.Symbol)
		}
	}
	fmt.Printf("  Remediation: %q\n  Review exception: %q\n", d.Remediation, d.Exception)
	return 0
}

func agentExplanation(review report.AgentReview, i int) any {
	f := review.Findings[i]
	d := review.Details[f.Fingerprint]
	module := review.Modules[d.Package]
	groups := review.Related(f.Fingerprint)
	return map[string]any{
		"groups": groups, "findings": review.Findings[i : i+1], "package": d.Package, "module": module,
		"check":                map[string]string{"id": f.ID, "remediation": d.Remediation, "exception": d.Exception},
		"extractionCandidates": d.ExtractionCandidates,
	}
}
