package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v5"
)

func workflowSchemas(t *testing.T) *jsonschema.Compiler {
	t.Helper()
	c := jsonschema.NewCompiler()
	for _, name := range []string{"result-v3", "agent-v1", "relationships-v1", "snapshot-v1", "verification-v1", "simulation-v1", "policy-v1", "context-v1"} {
		path := filepath.Join("schemas", "solidlint-"+name+".schema.json")
		data := workflowRead(t, path)
		var schema struct {
			ID string `json:"$id"`
		}
		if err := json.Unmarshal(data, &schema); err != nil {
			t.Fatal(err)
		}
		if err := c.AddResource(schema.ID, bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func checkWorkflowSchema(t *testing.T, c *jsonschema.Compiler, name, data string, corrupt func(map[string]any)) {
	t.Helper()
	schema, err := c.Compile("https://github.com/ExtroNovosib/solidify/schemas/solidlint-" + name + "-v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(data), &doc); err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(doc); err != nil {
		t.Fatalf("%s: %+v", name, err)
	}
	corrupt(doc)
	if schema.Validate(doc) == nil {
		t.Fatalf("%s accepted a malformed document", name)
	}
}

func TestWorkflowOutputSchemas(t *testing.T) {
	c := workflowSchemas(t)
	before := setupBoundary(t)
	checkWorkflowSchema(t, c, "snapshot", string(workflowRead(t, before)), func(doc map[string]any) {
		review := doc["review"].(map[string]any)
		review["scope"], review["revision"] = "changed-from", "HEAD"
	})
	out := filepath.Join(t.TempDir(), "review.json")
	invokeCode(t, 1, "check", "-agent-out", out, "./...")
	checkWorkflowSchema(t, c, "agent", string(workflowRead(t, out)), func(doc map[string]any) {
		doc["groups"].([]any)[0].(map[string]any)["fingerprints"] = []any{"invalid"}
	})
	ctx := invokeCode(t, 0, "context", "-format=json", "./...")
	checkWorkflowSchema(t, c, "context", ctx.stdout, func(doc map[string]any) {
		idx := doc["index"].(map[string]any)
		idx["symbols"].([]any)[0].(map[string]any)["unknown"] = true
	})
	split := candidateForTest(t, "split", splitBoundary)
	broken := candidateForTest(t, "broken", "package\n")
	sim := invokeCode(t, 2, "simulate", "-format=json", "-before", before, "./...", split, broken)
	checkWorkflowSchema(t, c, "simulation", sim.stdout, func(doc map[string]any) {
		doc["candidates"].([]any)[0].(map[string]any)["error"] = "both result and error"
	})
	workflowFile(t, "caller.go", "package sample\nfunc TryWrite() error {return UseRepository(&ReadOnly{})}\n")
	impact := invokeCode(t, 1, "impact", "-from=HEAD", "-format=json", "./...")
	checkWorkflowSchema(t, c, "verification", impact.stdout, func(doc map[string]any) {
		doc["risks"].([]any)[0].(map[string]any)["evidence"] = nil
	})
	workflowFile(t, "caller.go", "package sample\n")
	workflowFile(t, "repo.go", splitBoundary)
	verify := invokeCode(t, 0, "verify", "-format=json", "-before", before, "./...")
	checkWorkflowSchema(t, c, "verification", verify.stdout, func(doc map[string]any) {
		doc["changes"].([]any)[0].(map[string]any)["state"] = "fixed"
	})
	invokeCode(t, 0, "check", "-agent-out", out, "./...")
	checkWorkflowSchema(t, c, "agent", string(workflowRead(t, out)), func(doc map[string]any) {
		doc["groups"] = nil
	})
}

func TestArchitecturePolicyOutputSchema(t *testing.T) {
	c := workflowSchemas(t)
	dir := t.TempDir()
	writeCLIModule(t, dir, architecturePolicyYAML)
	result := invokeCode(t, 0, "policy", "-format=json", dir)
	checkWorkflowSchema(t, c, "policy", result.stdout, func(doc map[string]any) {
		doc["contracts"].([]any)[0].(map[string]any)["allowed_methods"] = true
	})
}
