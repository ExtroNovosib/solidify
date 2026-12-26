package analyzer

import (
	"maps"
	"slices"
)

type ArchitectureLayer struct {
	Packages         []string `yaml:"packages" json:"packages"`
	ForbiddenImports []string `yaml:"forbidden_imports" json:"forbidden_imports,omitempty"`
	ForbiddenLayers  []string `yaml:"forbidden_layers" json:"forbidden_layers,omitempty"`
}

type ArchitectureContract struct {
	Owner          string   `yaml:"owner" json:"owner"`
	Interface      string   `yaml:"interface" json:"interface"`
	AllowedMethods []string `yaml:"allowed_methods" json:"allowed_methods"`
}

type ArchitecturePolicy struct {
	LogicPackages          []string                     `json:"logic_packages"`
	ImplementationPackages []string                     `json:"implementation_packages"`
	CompositionRoots       []string                     `json:"composition_roots"`
	ISPConsumerPackages    []string                     `json:"isp_consumer_packages"`
	ISPSource              string                       `json:"isp_source"`
	Layers                 map[string]ArchitectureLayer `json:"layers,omitempty"`
	Contracts              []ContractStatus             `json:"contracts,omitempty"`
	Packages               []PackagePolicy              `json:"packages"`
	Checks                 []CheckCoverageStats         `json:"checks"`
	Warnings               []string                     `json:"warnings,omitempty"`
}

type ContractStatus struct {
	ArchitectureContract
	Status string `json:"status"`
	Reason string `json:"reason"`
}

type PackagePolicy struct {
	Package         string `json:"package"`
	Layer           string `json:"layer,omitempty"`
	Logic           bool   `json:"logic"`
	Implementation  bool   `json:"implementation"`
	CompositionRoot bool   `json:"composition_root"`
	ISPConsumer     bool   `json:"isp_consumer"`
}

// DescribeArchitecturePolicy reports the resolved scope without retaining compiler objects.
func DescribeArchitecturePolicy(pkgs []*packageFiles, cfg Config, plan ExecutionPlan) ArchitecturePolicy {
	p := ArchitecturePolicy{
		LogicPackages:          cfg.OCPLogicPackages,
		ImplementationPackages: cfg.OCPImplementationPackages,
		CompositionRoots:       cfg.OCPCompositionRoots,
		Layers:                 cfg.ArchitectureLayers,
		ISPConsumerPackages:    cfg.ISPConsumerPackages,
		ISPSource:              "isp.consumer_packages",
	}
	if len(p.ISPConsumerPackages) == 0 {
		p.ISPConsumerPackages, p.ISPSource = cfg.OCPLogicPackages, "architecture.logic_packages"
		if len(p.ISPConsumerPackages) == 0 {
			p.ISPSource = "all packages"
		}
	}
	for _, pkg := range pkgs {
		path := pkg.pkgPath
		root := matchesAnyPackagePattern(path, cfg.OCPCompositionRoots)
		p.Packages = append(p.Packages, PackagePolicy{
			Package: path, Layer: layerForPackage(path, cfg.ArchitectureLayers),
			Logic:           matchesAnyPackagePattern(path, cfg.OCPLogicPackages),
			Implementation:  matchesAnyPackagePattern(path, cfg.OCPImplementationPackages),
			CompositionRoot: root,
			ISPConsumer:     !root && (len(p.ISPConsumerPackages) == 0 || matchesAnyPackagePattern(path, p.ISPConsumerPackages)),
		})
	}
	for _, contract := range cfg.ArchitectureContracts {
		status, _ := inspectContract(pkgs, contract)
		p.Contracts = append(p.Contracts, status)
	}
	for _, check := range checkRegistry {
		if check.Rule == RuleDIP || check.ID == CheckOCPImplementationCoupling || check.ID == CheckISPUsageRatio || check.ID == CheckISPConsumerRole || check.ID == CheckISPUnusedDependency {
			coverage := checkCoverageFor(check, plan, cfg, pkgs)
			if missing := missingArchitectureRequirement(check.ID, cfg); missing != "" && coverage.Status == "not-selected" {
				coverage.Reason += ". " + missing
			}
			p.Checks = append(p.Checks, coverage)
		}
	}
	return p
}

func layerForPackage(path string, layers map[string]ArchitectureLayer) string {
	for _, name := range slices.Sorted(maps.Keys(layers)) {
		if matchesAnyPackagePattern(path, layers[name].Packages) {
			return name
		}
	}
	return ""
}
