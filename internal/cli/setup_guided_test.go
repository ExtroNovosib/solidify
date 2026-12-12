package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	baselinepkg "github.com/ExtroNovosib/solidify/internal/baseline"
)

func TestGuidedPreviewAndConsent(t *testing.T) {
	dir := t.TempDir()
	writeCLIModule(t, dir, "")
	ask := func(input string, wantErr bool) string {
		t.Helper()
		var out bytes.Buffer
		err := guidedInit(dir, "config", BuildInfo{Version: "v0.7.0"}, strings.NewReader(input), &out)
		if (err != nil) != wantErr {
			t.Fatalf("guided error %v, output %s", err, out.String())
		}
		return out.String()
	}
	invokeCode(t, 2, "init", "--guided", "-force", "-dir", dir)
	invokeCode(t, 2, "init", "--guided", "-dir", t.TempDir())
	ask("unknown\n", true)
	ask("\naccept\ntodo\n", true)
	ask("", true)
	preview := ask("\naccept\nreviewed dependency boundary\nno\n", false)
	for _, want := range []string{"example.com/clifixture", "2 packages", "SOLID-D/concrete-dependency", "Create .solidlint.yml", "Create " + guidedBaseline, "Cancelled"} {
		if !strings.Contains(preview, want) {
			t.Errorf("missing %s in %s", want, preview)
		}
	}
	for _, path := range []string{".solidlint.yml", ".github", ".pre-commit-config.yaml", guidedBaseline} {
		if _, err := os.Lstat(filepath.Join(dir, path)); !os.IsNotExist(err) {
			t.Fatalf("preview created %s", path)
		}
	}
	ask("github,pre-commit,make,gitlab\naccept\nreviewed dependency boundary\nyes\n", false)
	base := filepath.Join(dir, guidedBaseline)
	doc, err := baselinepkg.Load(base)
	if err != nil || len(doc.Entries) == 0 || doc.Entries[0].Reason != "reviewed dependency boundary" {
		t.Fatalf("baseline %v: %v", doc, err)
	}
	invokeCode(t, 0, "check", "-baseline", base, dir)
	for _, target := range []string{"github", "pre-commit", "make", "gitlab"} {
		path := integrations[target].files[0].path
		data := workflowRead(t, filepath.Join(dir, path))
		if !bytes.Contains(data, []byte(guidedBaseline)) || bytes.Contains(data, []byte("v0.6.0")) {
			t.Fatalf("incorrect integration %s", data)
		}
		if target != "make" {
			if err := yaml.Unmarshal(data, &map[string]any{}); err != nil {
				t.Fatalf("invalid template %s: %v", data, err)
			}
		}
	}
	before := workflowRead(t, base)
	again := ask("\n", false)
	if !strings.Contains(again, "No changes needed") || !bytes.Equal(workflowRead(t, base), before) {
		t.Fatalf("setup did not preserve existing files: %s", again)
	}
}

func TestGuidedKeepConfigurationWithoutAcceptingDebt(t *testing.T) {
	dir := t.TempDir()
	writeCLIModule(t, dir, "profile: stable\n")
	var output bytes.Buffer
	if err := guidedInit(dir, "make", testBuild, strings.NewReader("\ny\n"), &output); err != nil {
		t.Fatal(err)
	}
	if got := string(workflowRead(t, filepath.Join(dir, ".solidify.yml"))); got != "profile: stable\n" {
		t.Fatal(got)
	}
	if got := string(workflowRead(t, filepath.Join(dir, "solidlint.mk"))); strings.Contains(got, "baseline") {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(dir, guidedBaseline)); !os.IsNotExist(err) {
		t.Fatal("declining consent must not accept findings")
	}
}
