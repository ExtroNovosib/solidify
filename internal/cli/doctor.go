package cli

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

type environmentReport struct {
	Go         string                        `json:"go"`
	GolangCI   string                        `json:"golangci,omitempty"`
	Config     string                        `json:"config"`
	Profile    analyzer.Profile              `json:"profile"`
	CLIOnly    []analyzer.CheckID            `json:"cliOnly"`
	Plugin     []analyzer.CheckID            `json:"plugin"`
	Incomplete []string                      `json:"incomplete"`
	Coverage   []analyzer.CheckCoverageStats `json:"coverage"`
	Warnings   []string                      `json:"warnings"`
}

func runDoctor(args []string, build BuildInfo) int {
	opts, err := commandOptions("doctor", args)
	if err != nil {
		return optionExit(err)
	}
	policy, err := resolveCheckPolicy(opts, build)
	if err != nil {
		return configUsageError(err.Error())
	}
	tool, err := exec.LookPath("go")
	if err != nil {
		return configUsageError("doctor requires the Go toolchain on PATH")
	}
	plugin, _ := exec.LookPath("golangci-lint")
	env := environmentReport{Go: tool, GolangCI: plugin, Config: policy.configFile, Profile: policy.config.Profile}
	for _, id := range policy.plan.SelectedCheckIDs() {
		meta, _ := analyzer.CheckMetadata(id)
		if meta.Surfaces.Supports(analyzer.SurfaceModulePlugin) {
			env.Plugin = append(env.Plugin, id)
		} else {
			env.CLIOnly = append(env.CLIOnly, id)
		}
	}
	result, err := executeAnalysis(policy)
	if err != nil {
		return configUsageError(err.Error())
	}
	env.Warnings = result.warnings
	if len(result.stats.Packages) == 0 {
		env.Warnings = append(env.Warnings, "no packages were loaded")
	}
	for _, p := range result.stats.Packages {
		if !p.TypeComplete {
			env.Incomplete = append(env.Incomplete, p.Package)
		}
	}
	for _, c := range result.stats.CheckCoverage {
		if c.Status == "not-selected" {
			continue
		}
		env.Coverage = append(env.Coverage, c)
		if c.Status == "configuration-unavailable" {
			env.Warnings = append(env.Warnings, fmt.Sprintf("%s: %s", c.Check, c.Reason))
		}
	}
	if opts.format == "json" {
		return encodeCommandJSON(env)
	}
	printEnvironment(env)
	return 0
}

func printEnvironment(env environmentReport) {
	fmt.Println("Go", env.Go)
	if env.GolangCI == "" {
		fmt.Println("Optional golangci-lint not found on PATH")
	} else {
		fmt.Println("golangci-lint", env.GolangCI)
	}
	if env.Config == "" {
		env.Config = "defaults"
	}
	fmt.Printf("Configuration %s, profile %s\n", env.Config, env.Profile)
	fmt.Printf("CLI checks %d, supported by module plugin %d\n", len(env.Coverage), len(env.Plugin))
	if len(env.CLIOnly) > 0 {
		fmt.Println("CLI only", env.CLIOnly)
	}
	if len(env.Incomplete) > 0 {
		fmt.Println("Type information unavailable", strings.Join(env.Incomplete, ", "))
	}
	for _, w := range env.Warnings {
		fmt.Println("Warning", w)
	}
}
