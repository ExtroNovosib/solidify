package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
	configpkg "github.com/ExtroNovosib/solidify/internal/config"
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
	issues     []analyzer.Issue
	stats      analyzer.ExecutionStats
	warnings   []string
	timings    *analyzer.Timings
	suppressed []suppressedFinding
	expired    []string
	candidates map[string][]analyzer.SymbolGroup
}

func executeAnalysis(policy checkPolicy) (analysisResult, error) {
	opts := policy.options
	var result analysisResult
	if opts.timings {
		result.timings = &analyzer.Timings{}
	}
	packages, warnings, err := analyzer.LoadWorkspaceForRun(opts.paths, opts.includeTests, opts.analysis, policy.plan, policy.config.CacheEnabled, result.timings)
	if err != nil {
		return analysisResult{}, err
	}
	if err := analyzer.ValidateSuppressions(packages); err != nil {
		return analysisResult{}, err
	}
	run := analyzer.RunOptions{Timings: result.timings}
	if opts.changedFrom != "" {
		files, why := changedSources(opts)
		if why != "" {
			warnings = append(warnings, "changed-from: "+why+", scanning all packages")
		} else {
			run.ChangedFiles = files
		}
	}
	if opts.evaluate {
		run.OnSuppressed = func(issue analyzer.Issue, reason string) {
			result.suppressed = append(result.suppressed, suppressedFinding{issue.ID(), reason})
		}
	}
	issues, stats := analyzer.RunWithOptions(packages, policy.config, policy.plan, run)
	if err := analyzer.FinalizeIssues(issues, "workspace"); err != nil {
		return analysisResult{}, fmt.Errorf("internal analysis error: %w", err)
	}
	analyzer.ApplySeverity(issues, policy.fileConfig.Severities)
	issues = filterIssues(issues, policy.fileConfig.Excludes)
	warnings = append(warnings, stats.Warnings...)
	result.issues, result.stats, result.warnings = issues, stats, warnings
	result.stats.Warnings = warnings
	if opts.details {
		result.candidates = analyzer.ExtractionCandidates(packages, policy.config, issues)
	}
	return result, nil
}
