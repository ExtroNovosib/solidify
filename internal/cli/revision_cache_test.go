package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBaseRevisionCache(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	dir, cache := t.TempDir(), t.TempDir()
	writeCLIModule(t, dir, "")
	run := func(args ...string) {
		t.Helper()
		if _, err := git(dir, nil, args...); err != nil {
			t.Fatal(err)
		}
	}
	commit := func() {
		run("add", ".")
		run("-c", "user.name=Lint", "-c", "user.email=test@example.com", "commit", "-qm", "base")
	}
	run("init", "-q")
	commit()
	rev, err := resolveRevision([]string{filepath.Join(dir, "dep")}, "HEAD")
	if err != nil || rev.root != dir {
		t.Fatalf("nested target root = %q, want %q (err %v)", rev.root, dir, err)
	}
	if _, err := resolveRevision([]string{dir, cache}, "HEAD"); err == nil || !strings.Contains(err.Error(), "must be within") {
		t.Fatalf("expected rejection of target outside repository, got %v", err)
	}
	check := func(wantCode int, hit bool, flags ...string) {
		t.Helper()
		args := []string{"check", "-cache-dir", cache, "-cache-debug", "-new-from=HEAD", dir}
		result := invokeCode(t, wantCode, append(args, flags...)...)
		if strings.Contains(result.stderr, "comparison cache hit") != hit {
			t.Fatalf("want hit=%t, got %s", hit, result.stderr)
		}
	}
	check(0, false)
	check(0, true)
	check(0, false, "-cache=false")
	check(0, false, "-threshold=max_interface_methods=9")
	workflowFile(t, filepath.Join(dir, "wide.go"), "package clifixture\ntype Wide interface{A();B();C();D();E();F();G();H();I()}\n")
	check(1, true)
	commit()
	check(0, false)
	check(0, true)
	files, _ := filepath.Glob(filepath.Join(cache, "revisions", "*.json"))
	for _, file := range files {
		workflowFile(t, file, "{}")
	}
	check(0, false)
	t.Setenv("GOFLAGS", "-tags=example")
	check(0, false)
}

func TestBaseCacheExternalInputs(t *testing.T) {
	for name, content := range map[string]string{
		"go.mod":  "module example.com/m\nreplace example.com/a => ../local\n",
		"go.work": "use .", "ffi.go": "package clifixture\nimport \"C\"",
	} {
		dir := t.TempDir()
		writeCLIModule(t, dir, "")
		workflowFile(t, filepath.Join(dir, name), content)
		if selfContainedBase(dir) {
			t.Fatalf("cached %s", name)
		}
	}
	dir := t.TempDir()
	writeCLIModule(t, dir, "")
	if err := os.Symlink("service.go", filepath.Join(dir, "other.go")); err == nil && selfContainedBase(dir) {
		t.Fatal("cached symlink")
	}
}
