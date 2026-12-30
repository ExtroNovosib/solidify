package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
	configpkg "github.com/ExtroNovosib/solidify/internal/config"
	"github.com/ExtroNovosib/solidify/internal/report"
)

type checkPolicy struct {
	options    checkOptions
	config     analyzer.Config
	fileConfig analyzer.FileConfig
	enabled    map[analyzer.Rule]bool
	plan       analyzer.ExecutionPlan
	configFile string
}

func resolveCheckPolicy(options checkOptions, build BuildInfo) (checkPolicy, error) {
	cfg := analyzer.DefaultConfig()
	cfg.Profile = analyzer.ProfileStable
	configFile, discovered, fileConfig, err := loadCheckConfig(options)
	if err != nil {
		return checkPolicy{}, err
	}
	if configFile != "" {
		fileConfig.Apply(&cfg)
	}
	applyCheckOverrides(&cfg, &options, fileConfig)
	if len(options.thresholds) > 0 {
		if thresholdErr := configpkg.ApplyThresholds(&cfg, options.thresholds); thresholdErr != nil {
			return checkPolicy{}, fmt.Errorf("-threshold: %w", thresholdErr)
		}
	}
	cfg.CacheDir = options.cacheDir
	cfg.CacheEnabled = options.cache
	cfg.CacheDiagnostics = options.cacheDebug
	cfg.AnalysisMode = options.analysis
	cfg.IncludeTests = options.includeTests
	cfg.ToolVersion = build.Version
	cfg.ExcludedFiles = append([]string(nil), fileConfig.Excludes...)
	if validateErr := analyzer.ValidateConfig(cfg); validateErr != nil {
		return checkPolicy{}, validateErr
	}
	ruleSpec := options.rules
	if len(fileConfig.EnabledRules) > 0 && !options.set["rules"] {
		ruleSpec = strings.Join(fileConfig.EnabledRules, ",")
	}
	enabled, err := parseRules(ruleSpec)
	if err != nil {
		return checkPolicy{}, err
	}
	plan, err := analyzer.NewExecutionPlan(cfg, enabled, analyzer.SurfaceCLI)
	if err != nil {
		return checkPolicy{}, err
	}
	if discovered && !options.quiet {
		fmt.Fprintf(os.Stderr, "solidlint: using config %s (discovered from scan target); profile=%s checks=%d\n", configFile, plan.Profile(), len(plan.SelectedCheckIDs()))
	}
	return checkPolicy{options: options, config: cfg, fileConfig: fileConfig, enabled: enabled, plan: plan, configFile: configFile}, nil
}

// loadCheckConfig loads the explicit -config file or the one discovered from
// the scan targets; discovered reports the latter.
func loadCheckConfig(options checkOptions) (string, bool, analyzer.FileConfig, error) {
	configFile, discovered := options.configPath, false
	if configFile == "" {
		found, err := configpkg.FindForTargets(options.paths)
		if err != nil {
			return "", false, analyzer.FileConfig{}, err
		}
		configFile, discovered = found, found != ""
	}
	if configFile == "" {
		return "", false, analyzer.FileConfig{}, nil
	}
	fileConfig, err := configpkg.Load(configFile)
	if err != nil {
		return "", false, analyzer.FileConfig{}, err
	}
	return configFile, discovered, fileConfig, nil
}

func applyCheckOverrides(cfg *analyzer.Config, options *checkOptions, fileConfig analyzer.FileConfig) {
	if options.set["max-methods"] {
		cfg.MaxMethodsPerType = options.maxMethods
	}
	if options.set["max-func-lines"] {
		cfg.MaxFuncLines = options.maxFuncLines
	}
	if options.set["max-params"] {
		cfg.MaxFuncParams = options.maxParams
	}
	if options.set["max-switch-cases"] {
		cfg.MaxTypeSwitchCases = options.maxSwitchCases
	}
	if options.set["max-interface-methods"] {
		cfg.MaxInterfaceMethods = options.maxInterfaceMethods
	}
	if options.set["isp-min-methods"] {
		cfg.ISPMinMethods = options.ispMinMethods
	}
	if options.set["isp-usage-ratio-percent"] {
		cfg.ISPUsageRatioPercent = options.ispUsageRatioPercent
	}
	if fileConfig.FailLevel != "" && !options.set["fail-level"] {
		options.failLevel = string(fileConfig.FailLevel)
	}
	if options.set["profile"] || fileConfig.Profile == "" {
		cfg.Profile = analyzer.Profile(options.profile)
	}
	if options.set["enable-checks"] {
		cfg.EnabledChecks = parseCheckIDs(options.enabledChecks)
	}
}

type analysisResult struct {
	routines     []analyzer.RoutineEvidence
	index        analyzer.RelationshipIndex
	architecture analyzer.ArchitecturePolicy
	hidden       []report.Disposition
	sources      map[string]string
	workspace    analyzer.ReviewWorkspace
	totals       report.AgentTotals
	issues       []analyzer.Issue
	stats        analyzer.ExecutionStats
	warnings     []string
	timings      *analyzer.Timings
	suppressed   []suppressedFinding
	expired      []string
	candidates   map[string][]analyzer.SymbolGroup
}

func executeAnalysis(policy checkPolicy) (analysisResult, error) {
	opts := policy.options
	var result analysisResult
	if opts.timings {
		result.timings = &analyzer.Timings{}
	}
	packages, warnings, err := opts.session.LoadContext(opts.ctx, opts.paths, policy.config, policy.plan, result.timings, opts.simulation.environment())
	if err != nil {
		return analysisResult{}, err
	}
	if opts.ctx != nil && opts.ctx.Err() != nil {
		return result, opts.ctx.Err()
	}
	if err = analyzer.ValidateSuppressions(packages); err != nil {
		return analysisResult{}, err
	}
	collect := opts.agentOut != "" || opts.agentDetail == "advice" || opts.capture || opts.relationships
	if collect || opts.format == "agent" {
		result.workspace = analyzer.DescribeReviewWorkspace(packages, opts.paths)
		// RunWithOptions removes excluded and generated files in place. Record
		// their provenance while the original package universe is intact.
		if opts.capture {
			result.sources, err = result.workspace.ReviewSources(packages, policy.config)
			if err != nil {
				return analysisResult{}, err
			}
		}
	}
	run := result.runOptions(policy, collect, &warnings)
	issues, stats := analyzer.RunWithOptions(packages, policy.config, policy.plan, run)
	packages = packages[:len(stats.Packages)]
	if err = result.finalizeFindings(policy, issues, stats, warnings); err != nil {
		return analysisResult{}, err
	}
	if collect {
		result.index = analyzer.AnalyzeRelationships(packages, policy.config, result.issues, stats)
		result.architecture = analyzer.DescribeArchitecturePolicy(packages, policy.config, policy.plan)
		if opts.capturedPolicy != nil {
			*opts.capturedPolicy = result.architecture
		}
	}
	if opts.capture && opts.extended {
		result.routines, err = analyzer.ReviewRoutines(packages)
		if err != nil {
			return analysisResult{}, err
		}
	}
	if opts.details || collect {
		result.candidates = analyzer.ExtractionCandidates(packages, policy.config, result.issues)
	}
	return result, nil
}

func (r *analysisResult) finalizeFindings(policy checkPolicy, issues []analyzer.Issue, stats analyzer.ExecutionStats, warnings []string) error {
	if err := analyzer.FinalizeIssues(issues, "workspace"); err != nil {
		return fmt.Errorf("internal analysis error: %w", err)
	}
	analyzer.ApplySeverity(issues, policy.fileConfig.Severities)
	r.totals.AfterSuppression = len(issues)
	r.totals.BeforeSuppression += len(issues)
	if policy.options.capture {
		for _, issue := range issues {
			if analyzer.Excluded(filepath.ToSlash(issue.Pos.Filename), policy.fileConfig.Excludes) {
				r.recordHidden(issue, "excluded", "excluded by policy")
			}
		}
	}
	issues = filterIssues(issues, policy.fileConfig.Excludes)
	r.totals.AfterExclusions = len(issues)
	warnings = append(warnings, stats.Warnings...)
	r.issues, r.stats, r.warnings = issues, stats, warnings
	r.stats.Warnings = warnings
	return nil
}

func (r *analysisResult) runOptions(policy checkPolicy, collect bool, warnings *[]string) analyzer.RunOptions {
	opts := policy.options
	run := analyzer.RunOptions{Timings: r.timings}
	if opts.changedFrom != "" {
		files, why := changedSources(opts)
		if why != "" {
			*warnings = append(*warnings, "changed-from: "+why+", scanning all packages")
		} else {
			run.ChangedFiles = files
		}
	}
	if collect {
		run.OnSuppressed = func(issue analyzer.Issue, reason string) {
			r.totals.BeforeSuppression++
			if opts.capture {
				hidden := []analyzer.Issue{issue}
				analyzer.ApplySeverity(hidden, policy.fileConfig.Severities)
				r.recordHidden(hidden[0], "suppressed", reason)
			}
		}
	}
	if opts.evaluate {
		run.OnSuppressed = func(issue analyzer.Issue, reason string) {
			r.suppressed = append(r.suppressed, suppressedFinding{issue.ID(), reason})
		}
	}
	return run
}
