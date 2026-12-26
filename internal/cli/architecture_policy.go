package cli

import (
	"fmt"
	"maps"
	"slices"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

func runPolicy(args []string, build BuildInfo) int {
	options, err := commandOptions("policy", args)
	if err != nil {
		return optionExit(err)
	}
	policy, err := resolveCheckPolicy(options, build)
	if err != nil {
		return configUsageError(err.Error())
	}
	result, err := loadArchitecturePolicy(policy)
	if err != nil {
		return configUsageError(err.Error())
	}
	if options.format == "json" {
		return encodeCommandJSON(result)
	}
	renderArchitecturePolicy(result)
	return 0
}

func loadArchitecturePolicy(policy checkPolicy) (analyzer.ArchitecturePolicy, error) {
	opts := policy.options
	packages, warnings, err := opts.session.Load(opts.paths, policy.config, policy.plan, nil)
	if err != nil {
		return analyzer.ArchitecturePolicy{}, err
	}
	packages = analyzer.ApplyWorkspaceFilePolicy(packages, policy.config.ExcludedFiles)
	result := analyzer.DescribeArchitecturePolicy(packages, policy.config, policy.plan)
	result.Warnings = append(result.Warnings, warnings...)
	return result, nil
}

func renderArchitecturePolicy(p analyzer.ArchitecturePolicy) {
	fmt.Printf("logic_packages=%q\nimplementation_packages=%q\ncomposition_roots=%q\nisp.consumer_packages=%q source=%q (composition roots excluded)\n", p.LogicPackages, p.ImplementationPackages, p.CompositionRoots, p.ISPConsumerPackages, p.ISPSource)
	for _, name := range slices.Sorted(maps.Keys(p.Layers)) {
		layer := p.Layers[name]
		fmt.Printf("layer=%q packages=%q forbidden_imports=%q forbidden_layers=%q\n", name, layer.Packages, layer.ForbiddenImports, layer.ForbiddenLayers)
	}
	for _, pkg := range p.Packages {
		fmt.Printf("package=%q layer=%q logic=%t implementation=%t composition_root=%t isp_consumer=%t\n", pkg.Package, pkg.Layer, pkg.Logic, pkg.Implementation, pkg.CompositionRoot, pkg.ISPConsumer)
	}
	for _, c := range p.Contracts {
		fmt.Printf("contract=%s.%s allowed_methods=%q %s %s\n", c.Owner, c.Interface, c.AllowedMethods, c.Status, c.Reason)
	}
	for _, check := range p.Checks {
		fmt.Printf("%s %s %s\n", check.Check, check.Status, check.Reason)
	}
	for _, warning := range p.Warnings {
		fmt.Printf("warning %q\n", warning)
	}
}
