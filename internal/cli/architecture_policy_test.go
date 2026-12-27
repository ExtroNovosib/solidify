package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

const architecturePolicyYAML = `
architecture:
  logic_packages: [example.com/clifixture]
  composition_roots: [example.com/clifixture/dep]
  layers:
    service:
      packages: [example.com/clifixture]
      forbidden_layers: [storage]
    storage:
      packages: [example.com/clifixture/dep]
  contracts:
    - owner: example.com/clifixture
      interface: Reader
      allowed_methods: [Read]
`

func TestArchitecturePolicyCommand(t *testing.T) {
	dir := t.TempDir()
	writeCLIModule(t, dir, architecturePolicyYAML)
	if err := os.WriteFile(filepath.Join(dir, "reader.go"), []byte("package clifixture\ntype Reader interface{Read();Delete()}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	result := captureInvocation(t, []string{"policy", "-cache=false", "-format=agent", dir})
	if result.code != 0 {
		t.Fatal(result)
	}
	for _, part := range []string{"logic_packages=", "implementation_packages=", "composition_roots=", "isp.consumer_packages=", "source=\"architecture.logic_packages\"", "forbidden_layers=[\"storage\"]", "contract=example.com/clifixture.Reader", "violation", "Delete", "architecture.implementation_packages must both be configured"} {
		if !strings.Contains(result.stdout, part) {
			t.Errorf("missing %q in %s", part, result.stdout)
		}
	}
	result = captureInvocation(t, []string{"policy", "-cache=false", "-format=json", filepath.Join(dir, "dep")})
	var policy analyzer.ArchitecturePolicy
	if err := json.Unmarshal([]byte(result.stdout), &policy); err != nil || result.code != 0 {
		t.Fatalf("json: %v %+v", err, result)
	}
	if len(policy.Packages) != 1 || !policy.Packages[0].CompositionRoot || policy.Packages[0].ISPConsumer || policy.Packages[0].Layer != "storage" || len(policy.Contracts) != 1 || policy.Contracts[0].Status != "unverified" {
		t.Fatalf("scope: %+v", policy)
	}
	result = captureInvocation(t, []string{"check", "-print-config", dir})
	if result.code != 0 || !strings.Contains(result.stdout, "ArchitectureLayers") || !strings.Contains(result.stdout, "ArchitectureContracts") {
		t.Fatal(result)
	}
	result = captureInvocation(t, []string{"check", "-cache=false", dir})
	if result.code != 1 || !strings.Contains(result.stdout, "SOLID-D/layer-import") || !strings.Contains(result.stdout, "SOLID-D/interface-contract") {
		t.Fatal(result)
	}
	writeCLIModule(t, dir, "disabled_checks: [SOLID-D/interface-contract]\n"+architecturePolicyYAML)
	result = captureInvocation(t, []string{"check", "-cache=false", dir})
	if result.code != 1 || !strings.Contains(result.stdout, "SOLID-D/layer-import") || strings.Contains(result.stdout, "SOLID-D/interface-contract") {
		t.Fatalf("disabled contract affected the layer check: %+v", result)
	}
	result = captureInvocation(t, []string{"policy", "-cache=false", "-format=agent", "-limit=1", dir})
	if result.code != 2 {
		t.Fatal("policy accepted a finding limit")
	}
}

func TestArchitectureAgentDigest(t *testing.T) {
	dir := t.TempDir()
	writeCLIModule(t, dir, architecturePolicyYAML)
	digest := func() string {
		t.Helper()
		opts, err := commandOptions("policy", []string{"-quiet", dir})
		if err != nil {
			t.Fatal(err)
		}
		policy, err := resolveCheckPolicy(opts, BuildInfo{})
		if err != nil {
			t.Fatal(err)
		}
		id, _, err := reviewDigests(policy, dir)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	before := digest()
	writeCLIModule(t, dir, strings.Replace(architecturePolicyYAML, "[Read]", "[Read, Delete]", 1))
	if digest() == before {
		t.Fatal("contract-only change reused agent policy digest")
	}
	writeCLIModule(t, dir, strings.Replace(architecturePolicyYAML, "forbidden_layers: [storage]", "forbidden_imports: [database/sql]", 1))
	if digest() == before {
		t.Fatal("layer-only change reused agent policy digest")
	}
}
