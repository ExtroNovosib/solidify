package analyzer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArchitectureValidation(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"unknown", "layers: {api: {packages: [api], forbidden_layers: [db]}}", "unknown layer"},
		{"overlap", "layers: {api: {packages: [shop/**]}, db: {packages: [shop/db]}}", "overlapping"},
		{"glob overlap", "layers: {api: {packages: ['shop/a*']}, db: {packages: ['shop/*z']}}", "overlapping"},
		{"disjoint", "layers: {api: {packages: ['shop/[a-c]*']}, db: {packages: ['shop/[d-z]*']}}", ""},
		{"same layer", "layers: {db: {packages: [db], forbidden_layers: [db]}}", "itself"},
		{"self conflict", "layers: {db: {packages: [db/**], forbidden_imports: [db]}}", "conflicts"},
		{"empty layer", "layers: {db: {packages: []}}", "packages"},
		{"empty value", "layers: {db: {packages: ['']}}", "invalid"},
		{"bad pattern", "layers: {db: {packages: ['a/[']}}", "invalid"},
		{"null entry", "layers: {db: {packages: [db,null]}}", "non-empty string"},
		{"numeric entry", "contracts: [{owner: 42, interface: Port, allowed_methods: [Use]}]", "non-empty string"},
		{"owner with separator", "contracts: [{owner: 'app;kind', interface: Port, allowed_methods: [Use]}]", "owner"},
		{"unknown field", "layers: {db: {packages: [db], forbid: [a]}}", "forbid"},
		{"duplicate pattern", "layers: {db: {packages: [db,db]}}", "duplicate"},
		{"duplicate method", "contracts: [{owner: app, interface: Port, allowed_methods: [Use, Use]}]", "duplicate"},
		{"duplicate declaration", "contracts: [{owner: app, interface: Port, allowed_methods: [Use]}, {owner: app, interface: Port, allowed_methods: [Read]}]", "duplicate"},
		{"invalid owner", "contracts: [{owner: app/**, interface: Port, allowed_methods: [Use]}]", "owner"},
		{"invalid interface", "contracts: [{owner: app, interface: type, allowed_methods: [Use]}]", "interface"},
		{"empty methods", "contracts: [{owner: app, interface: Port, allowed_methods: []}]", "allowed_methods"},
		{"invalid method", "contracts: [{owner: app, interface: Port, allowed_methods: ['Use()']}]", "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), ".solidlint.yml")
			writePolicyFixture(t, file, "architecture:\n  "+tc.body+"\n")
			_, err := LoadFileConfig(file)
			if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("validation = %v, want %q", err, tc.want)
			}
		})
	}
	cfg := DefaultConfig()
	cfg.ArchitectureContracts = []ArchitectureContract{{Owner: "app"}}
	if ValidateConfig(cfg) == nil {
		t.Fatal("programmatic validation missed invalid contract")
	}
}

func TestArchitectureLayerImports(t *testing.T) {
	root := writeArchitectureFixture(t)
	typed, _, err := LoadWorkspace([]string{root}, false, "types")
	if err != nil {
		t.Fatal(err)
	}
	legacy := emitDIPLayerImport(typed, dipArchitectureConfig())
	if len(legacy) != 1 {
		t.Fatal(legacy)
	}
	for _, mode := range []string{"types", "syntax", "auto"} {
		pkgs, _, err := LoadWorkspace([]string{root}, false, mode)
		if err != nil {
			t.Fatal(err)
		}
		cfg := dipArchitectureConfig()
		cfg.AnalysisMode = mode
		cfg.ArchitectureLayers = map[string]ArchitectureLayer{
			"orders": {Packages: []string{"example.com/diparch/service", "example.com/diparch/cmd/**"}, ForbiddenLayers: []string{"db"}},
			"db":     {Packages: []string{"example.com/diparch/adapters/**"}},
		}
		if err := ValidateConfig(cfg); err != nil {
			t.Fatal(err)
		}
		if got := emitDIPLayerImport(pkgs, cfg); len(got) != 1 || got[0].Evidence != legacy[0].Evidence || got[0].Message != legacy[0].Message {
			t.Fatalf("legacy changed under overlapping rules: %v", got)
		}
		cfg.OCPLogicPackages = nil
		cfg.OCPImplementationPackages = nil
		issues, stats := RunPlan(pkgs, cfg, sessionPlan(t, cfg))
		layers := issuesWithCheck(issues, CheckDIPLayerImport)
		if len(layers) != 1 || layers[0].Evidence != legacy[0].Evidence || coverageByCheck(t, stats)[CheckDIPLayerImport].Status == "configuration-unavailable" {
			t.Fatalf("named layers in %s: %v", mode, layers)
		}
		layer := cfg.ArchitectureLayers["orders"]
		layer.ForbiddenLayers = nil
		layer.ForbiddenImports = []string{"example.com/diparch/adapters/p*"}
		cfg.ArchitectureLayers["orders"] = layer
		if got := emitDIPLayerImport(pkgs, cfg); len(got) != 1 || got[0].Evidence != legacy[0].Evidence {
			t.Fatal(got)
		}
		cfg.Profile = ProfileStable
		stable, _ := RunPlan(pkgs, cfg, sessionPlan(t, cfg))
		if got := issuesWithCheck(stable, CheckDIPLayerImport); len(got) != 1 || got[0].Evidence != legacy[0].Evidence {
			t.Fatalf("stable layer evidence in %s: %v", mode, got)
		}
		cfg.DisabledChecks = []CheckID{CheckDIPLayerImport}
		disabled, _ := RunPlan(pkgs, cfg, sessionPlan(t, cfg))
		if hasCheck(disabled, CheckDIPLayerImport) {
			t.Fatal("disabled layer check ran")
		}
	}
}

func TestStableArchitectureRequiresPolicy(t *testing.T) {
	root := writeArchitectureFixture(t)
	cfg := DefaultConfig()
	cfg.Profile = ProfileStable
	cfg.CacheDir = t.TempDir()
	cfg.CacheEnabled = true
	pkgs := sessionLoad(t, nil, root, cfg)
	plan := sessionPlan(t, cfg)
	issues, stats := RunPlan(pkgs, cfg, plan)
	coverage := coverageByCheck(t, stats)
	for _, id := range []CheckID{CheckDIPLayerImport, CheckDIPInterfaceContract} {
		if hasCheck(issues, id) || coverage[id].Status != "configuration-unavailable" {
			t.Fatalf("without policy: %s %v", id, coverage[id])
		}
	}
	for _, group := range stats.Groups {
		if group.Name == "dip-program" && (group.Executions != 0 || group.CacheHits != 0 || group.CacheMisses != 0) {
			t.Fatalf("unconfigured policy did work: %+v", group)
		}
	}
	// Reuse the selection. Only the policy changed.
	legacy := dipArchitectureConfig()
	cfg.OCPLogicPackages = legacy.OCPLogicPackages
	cfg.OCPImplementationPackages = legacy.OCPImplementationPackages
	cfg.OCPCompositionRoots = legacy.OCPCompositionRoots
	issues, stats = RunPlan(pkgs, cfg, plan)
	if got := issuesWithCheck(issues, CheckDIPLayerImport); len(got) != 1 || dipProgramHit(stats) {
		t.Fatalf("legacy policy: %v, stats: %v", got, stats.Groups)
	}
}

func TestStableLayerHTTPImportSpellings(t *testing.T) {
	root := t.TempDir()
	initTempModule(t, root)
	for pkg, src := range map[string]string{
		"status": "import h `net/http`\nconst Code = h.StatusOK\n",
		"client": "import h \"net/http\"\nimport codes \"net/http\"\nvar Client h.Client\nconst Code = codes.StatusOK\n",
	} {
		if err := os.Mkdir(filepath.Join(root, pkg), 0o700); err != nil {
			t.Fatal(err)
		}
		writePolicyFixture(t, filepath.Join(root, pkg, "http.go"), "package "+pkg+"\n"+src)
	}
	cfg := DefaultConfig()
	cfg.Profile = ProfileStable
	cfg.OCPLogicPackages = []string{"tempmod/**"}
	cfg.OCPImplementationPackages = []string{"tempmod/adapters/**"}
	for _, mode := range []string{"types", "auto", "syntax"} {
		cfg.AnalysisMode = mode
		pkgs := sessionLoad(t, nil, root, cfg)
		got := issuesWithCheck(Run(pkgs, cfg, nil), CheckDIPLayerImport)
		if len(got) != 1 || got[0].Evidence != "layer-import:from=tempmod/client;to=net/http" {
			t.Errorf("%s: expected only the behavioral import, got %v", mode, got)
		}
	}
}

func TestArchitectureContractScope(t *testing.T) {
	root := sessionFixture(t)
	cfg := DefaultConfig()
	cfg.CacheEnabled = false
	cfg.AnalysisMode = "types"
	cfg.ArchitectureContracts = []ArchitectureContract{
		{Owner: "tempmod/api", Interface: "Backend", AllowedMethods: []string{"Ping"}},
		{Owner: "tempmod/bridge", Interface: "Backend", AllowedMethods: []string{"Ping", "Close"}},
		{Owner: "tempmod/other", Interface: "Backend", AllowedMethods: []string{"Ping"}},
		{Owner: "unloaded", Interface: "Backend", AllowedMethods: []string{"Ping"}},
	}
	pkgs := sessionLoad(t, nil, root, cfg)
	plan := sessionPlan(t, cfg)
	policy := DescribeArchitecturePolicy(pkgs, cfg, plan)
	if len(policy.Contracts) != 4 || policy.Contracts[3].Status != "unverified" || !strings.Contains(policy.Contracts[3].Reason, "outside") {
		t.Fatal(policy.Contracts)
	}
	issues, stats := RunPlan(pkgs, cfg, plan)
	contract := issuesWithCheck(issues, CheckDIPInterfaceContract)
	if len(contract) != 3 || coverageByCheck(t, stats)[CheckDIPInterfaceContract].Status != "partial" {
		t.Fatalf("contracts %v stats %v", contract, stats)
	}
	for _, expected := range []string{"unauthorized-method;methods=Close", "moved-owner;to=tempmod/api", "missing-owner"} {
		found := false
		for _, issue := range contract {
			found = found || strings.Contains(issue.Evidence, expected)
		}
		if !found {
			t.Fatalf("missing %s: %v", expected, contract)
		}
	}
	cfg.AnalysisMode = "syntax"
	issues, stats = RunPlan(sessionLoad(t, nil, root, cfg), cfg, sessionPlan(t, cfg))
	if hasCheck(issues, CheckDIPInterfaceContract) || coverageByCheck(t, stats)[CheckDIPInterfaceContract].Status != "unavailable" {
		t.Fatal("syntax mode claimed contract verification")
	}
}

func TestArchitectureContractEmbeddedAndSuppressed(t *testing.T) {
	pkgs := tunnelPackages(t, map[string]string{
		"orders/api.go":    "package orders\ntype Writer interface { Save() }\n//solidlint:ignore SOLID-D/interface-contract temporary migration\ntype Reader interface { Read(); Writer }\n",
		"unrelated/api.go": "package unrelated\ntype Reader interface { Delete() }\n",
	})
	cfg := DefaultConfig()
	cfg.CacheEnabled = false
	cfg.Profile = ProfileStable
	cfg.EnabledChecks = []CheckID{CheckDIPInterfaceContract}
	cfg.ArchitectureContracts = []ArchitectureContract{{Owner: "example.com/calibration/orders", Interface: "Reader", AllowedMethods: []string{"Read"}}}
	status, issues := inspectContract(pkgs, cfg.ArchitectureContracts[0])
	if status.Status != "violation" || len(issues) != 1 || !strings.Contains(issues[0].Evidence, "methods=Save") {
		t.Fatalf("status %v, issues %v", status, issues)
	}
	if err := ValidateSuppressions(pkgs); err != nil {
		t.Fatal(err)
	}
	suppressed, stats := RunPlan(pkgs, cfg, sessionPlan(t, cfg))
	if hasCheck(suppressed, CheckDIPInterfaceContract) || coverageByCheck(t, stats)[CheckDIPInterfaceContract].Status != "complete" {
		t.Fatal("explicit contract selection or suppression failed")
	}
}

func TestArchitecturePolicyInvalidatesCacheAndSession(t *testing.T) {
	root := sessionFixture(t)
	cfg := DefaultConfig()
	cfg.Profile = ProfileStable
	cfg.AnalysisMode = "types"
	cfg.CacheDir = t.TempDir()
	cfg.CacheEnabled = true
	cfg.ArchitectureContracts = []ArchitectureContract{{Owner: "tempmod/api", Interface: "Backend", AllowedMethods: []string{"Ping"}}}
	plan := sessionPlan(t, cfg)
	before := RevisionCacheIdentity(cfg, plan, cfg.CacheDir)
	var session WorkspaceSession
	pkgs := sessionLoad(t, &session, root, cfg)
	first, _ := RunPlan(pkgs, cfg, plan)
	warm, stats := RunPlan(sessionLoad(t, &session, root, cfg), cfg, plan)
	if !hasCheck(first, CheckDIPInterfaceContract) || issueSignatures(first) != issueSignatures(warm) {
		t.Fatalf("warm cache changed: %v %v", first, warm)
	}
	if !dipProgramHit(stats) {
		t.Fatal("program cache not reused")
	}
	cfg.ArchitectureContracts[0].AllowedMethods = []string{"Ping", "Close"}
	changed := sessionLoad(t, &session, root, cfg)
	if changed[0].info == pkgs[0].info || before == "" || before == RevisionCacheIdentity(cfg, plan, cfg.CacheDir) {
		t.Fatal("policy-only edit reused session or Git cache")
	}
	after, stats := RunPlan(changed, cfg, plan)
	if hasCheck(after, CheckDIPInterfaceContract) || dipProgramHit(stats) {
		t.Fatal("stale contract finding or cached decision")
	}
	cfg.ArchitectureLayers = map[string]ArchitectureLayer{"consumer": {Packages: []string{"tempmod/consumer"}, ForbiddenImports: []string{"tempmod/bridge"}}}
	after, stats = RunPlan(sessionLoad(t, &session, root, cfg), cfg, plan)
	if !hasCheck(after, CheckDIPLayerImport) || dipProgramHit(stats) {
		t.Fatal("stale layer decision")
	}
}

func dipProgramHit(stats ExecutionStats) bool {
	for _, group := range stats.Groups {
		if group.Name == "dip-program" {
			return group.CacheHits == 1
		}
	}
	return false
}

func TestArchitectureContractIncompleteOwner(t *testing.T) {
	for _, tc := range []struct{ name, source, excluded string }{
		{"excluded", "package api\ntype Port interface { Extra() }\n", "api/port.go"},
		{"generated", "// Code generated by test. DO NOT EDIT.\npackage api\ntype Port interface { Extra() }\n", ""},
		{"incomplete", "package api\ntype Port interface { Extra(Unknown) }\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := sessionFixture(t)
			writePolicyFixture(t, filepath.Join(root, "api", "port.go"), tc.source)
			cfg := DefaultConfig()
			cfg.AnalysisMode = "auto"
			cfg.CacheEnabled = false
			if tc.excluded != "" {
				cfg.ExcludedFiles = []string{tc.excluded}
			}
			cfg.ArchitectureContracts = []ArchitectureContract{{Owner: "tempmod/api", Interface: "Port", AllowedMethods: []string{"Ping"}}}
			pkgs, _, err := LoadWorkspace([]string{root}, false, "auto")
			if err != nil {
				t.Fatal(err)
			}
			issues, stats := RunPlan(pkgs, cfg, sessionPlan(t, cfg))
			if hasCheck(issues, CheckDIPInterfaceContract) || coverageByCheck(t, stats)[CheckDIPInterfaceContract].Status != "unavailable" {
				t.Fatalf("unverified owner: %v %+v", issues, stats.CheckCoverage)
			}
		})
	}
}
