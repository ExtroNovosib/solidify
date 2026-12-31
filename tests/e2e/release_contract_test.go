package e2e_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestReleaseWorkflowContract(t *testing.T) {
	dir := filepath.Join(repositoryRoot(t), ".github", "workflows")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && name != "release.yml" && (strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml")) {
			t.Errorf("unexpected workflow %q", name)
		}
	}

	data, err := os.ReadFile(filepath.Join(dir, "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		On map[string]map[string][]string `yaml:"on"`
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	push := workflow.On["push"]
	if len(workflow.On) != 1 || len(push) != 1 || !slices.Equal(push["tags"], []string{"v*"}) {
		t.Error("release.yml should run only on version tag pushes")
	}

	release := strings.ReplaceAll(string(data), "\r\n", "\n")
	if strings.Contains(release, "@latest") || regexp.MustCompile(`version:\s*latest\b`).MatchString(release) {
		t.Error("release.yml uses an unpinned latest version")
	}
	jobs := strings.Count(release, "runs-on:")
	if timeouts := strings.Count(release, "timeout-minutes:"); jobs == 0 || timeouts != jobs {
		t.Errorf("release.yml has %d timeout-minutes for %d jobs", timeouts, jobs)
	}
	if !regexp.MustCompile(`goreleaser/goreleaser-action@v7\n\s+with: \{[^}]*version: v2\.17\.1`).MatchString(release) {
		t.Error("release.yml does not pin goreleaser-action@v7 to GoReleaser v2.17.1")
	}
	if !strings.Contains(release, "concurrency:\n  group: ${{ github.workflow }}-${{ github.ref }}") {
		t.Error("release.yml has no per-ref concurrency group")
	}
	if strings.Contains(release, "cancel-in-progress: true") {
		t.Error("release.yml must not cancel an in-progress release")
	}
}
