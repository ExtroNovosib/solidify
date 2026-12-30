package cli

import (
	"fmt"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

type architectureContext struct {
	workspace     analyzer.ReviewWorkspace
	SchemaVersion int                         `json:"schemaVersion"`
	Policy        analyzer.ArchitecturePolicy `json:"policy"`
	PolicySource  string                      `json:"policySource"`
	Analysis      string                      `json:"analysis"`
	Coverage      analyzer.ExecutionStats     `json:"coverage"`
	Index         analyzer.RelationshipIndex  `json:"index"`
}

func contextReview(p checkPolicy, _ BuildInfo, kind, name string) (any, error) {
	a, err := loadContext(p)
	if err != nil {
		return nil, err
	}
	a.Index, err = a.Index.Select(kind, name)
	return a, err
}

func loadContext(p checkPolicy) (architectureContext, error) {
	p.options.relationships = true
	result, err := executeAnalysis(p)
	if err != nil {
		return architectureContext{}, err
	}
	source := "defaults and CLI flags"
	if p.configFile != "" {
		source = "configuration file and CLI flags"
	}
	return architectureContext{result.workspace, 1, result.architecture, source, p.options.analysis, result.stats, result.index}, nil
}

func runContext(p checkPolicy, build BuildInfo) int {
	o := p.options
	kind, name := "", ""
	for _, sel := range [][2]string{{"symbol", o.symbol}, {"interface", o.iface}, {"constructor", o.constructor}, {"package", o.pkg}} {
		if o.set[sel[0]] {
			if sel[1] == "" || kind != "" {
				return configUsageError("choose a single nonempty -symbol, -interface, -constructor or -package")
			}
			kind, name = sel[0], sel[1]
		}
	}
	value, err := contextReview(p, build, kind, name)
	if err != nil {
		return configUsageError(err.Error())
	}
	if o.format == "json" {
		return encodeCommandJSON(value)
	}
	c := value.(architectureContext)
	fmt.Printf("analysis=%s packages=%d declarations=%d policy=%q\n", c.Analysis, len(c.Coverage.Packages), len(c.Index.Symbols), c.PolicySource)
	fmt.Printf("configured logic=%q implementation=%q roots=%q isp=%q\n", c.Policy.LogicPackages, c.Policy.ImplementationPackages, c.Policy.CompositionRoots, c.Policy.ISPConsumerPackages)
	for _, s := range c.Index.Symbols {
		fmt.Printf("%s %q at %q:%d\n", s.Kind, s.Qualified, s.Location.Path, s.Location.Line)
		printItems("methods", s.Methods)
		printItems("implementations", s.Implementations)
		printItems("dependencies", s.Dependencies)
		printItems("used signatures", s.Signatures)
		for _, group := range s.Clusters {
			printItems("inferred cluster", group.Symbols)
		}
		for _, site := range s.Evidence {
			fmt.Printf("  %s %q %q:%d\n", site.Kind, site.Symbol, site.Path, site.Line)
		}
	}
	for _, g := range c.Index.Groups {
		fmt.Printf("risk %q  %q\n", g.Summary, g.Advice)
	}
	for _, item := range c.Coverage.CheckCoverage {
		if item.Status != "complete" && item.Status != "not-selected" {
			fmt.Printf("  %s %s\n", item.Check, item.Status)
		}
	}
	printItems("limitations", c.Index.Limitations)
	printItems("warnings", c.Coverage.Warnings)
	return 0
}

func printItems(label string, items []string) {
	if len(items) > 0 {
		fmt.Printf("  %s %q\n", label, strings.Join(items, ", "))
	}
}
