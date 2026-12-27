package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runCandidatePatch(t *testing.T, root, body string) error {
	t.Helper()
	patch := filepath.Join(t.TempDir(), "candidate.diff")
	workflowFile(t, patch, body)
	return applyCandidate(root, patch, map[string]bool{})
}

func TestCandidatePatchSections(t *testing.T) {
	root := t.TempDir()
	workflowFile(t, filepath.Join(root, "p.go"), "one\ntwo\nthree")
	workflowFile(t, filepath.Join(root, "old.go"), "old\n")
	err := runCandidatePatch(t, root, `diff --git a/p.go b/p.go
index a1b2c3d..c3d4e5f 100644
--- a/p.go
+++ b/p.go
@@ -0,0 +1 @@
+zero
@@ -2,2 +3,2 @@ section
 two
-three
\ No newline at end of file
+THREE
\ No newline at end of file
diff --git a/old.go b/old.go
deleted file mode 100644
index abcabcd..0000000
--- a/old.go
+++ /dev/null
@@ -1 +0,0 @@
-old
diff --git a/sub/new.go b/sub/new.go
new file mode 100644
index 0000000..abcabcd
--- /dev/null
+++ b/sub/new.go
@@ -0,0 +1 @@
+package sub
`)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"p.go": "zero\none\ntwo\nTHREE", "sub/new.go": "package sub\n"} {
		if got := string(workflowRead(t, filepath.Join(root, name))); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "old.go")); !os.IsNotExist(err) {
		t.Fatalf("expected deletion, got %v", err)
	}
}

func TestCandidatePatchRejectsMalformedSections(t *testing.T) {
	const header = "--- a/p.go\n+++ b/p.go\n"
	const change = "@@ -1 +1 @@\n-one\n+ONE\n"
	for name, body := range map[string]string{
		"empty":                "",
		"header only":          header,
		"zero offset":          header + "@@ -0 +1 @@\n-one\n+ONE\n",
		"offset mismatch":      header + "@@ -1 +2 @@\n-one\n+ONE\n",
		"insertion beyond end": header + "@@ -3,0 +4 @@\n+three\n",
		"repeated range":       header + change + change,
		"overflow":             header + "@@ -2147483648 +1 @@\n-one\n+ONE\n",
		"context":              header + "@@ -1 +1 @@\n-two\n+ONE\n",
		"missing line":         header + "@@ -1,2 +1 @@\n-one\n+ONE\n",
		"extra line":           header + change + "+more\n",
		"empty hunk":           header + "@@ -0,0 +0,0 @@\n",
		"context only":         header + "@@ -1 +1 @@\n one\n",
		"truncated":            header + "@@ -1 +1 @@\n-one\n+ONE",
		"mid-file EOF":         header + change + "\\ No newline at end of file\n",
		"nontext":              header + change + "\x00\n",
		"duplicate":            header + change + header + "@@ -2 +2 @@\n-two\n+TWO\n",
		"rename":               "--- a/p.go\n+++ b/q.go\n" + change,
		"create existing":      "--- /dev/null\n+++ b/p.go\n@@ -0,0 +1 @@\n+replace\n",
		"partial deletion":     "--- a/p.go\n+++ /dev/null\n@@ -1 +0,0 @@\n-one\n",
		"metadata path":        "diff --git a/q.go b/p.go\n" + header + change,
		"inconsistent mode":    "diff --git a/p.go b/p.go\nnew file mode 100644\n" + header + change,
		"symlink mode":         "diff --git a/p.go b/p.go\nindex abc..def 120000\n" + header + change,
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			workflowFile(t, filepath.Join(root, "p.go"), "one\ntwo\n")
			if err := runCandidatePatch(t, root, body); err == nil {
				t.Fatal("accepted malformed patch")
			}
		})
	}
}

func TestCandidatePatchConfinesWrites(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	target := filepath.Join(outside, "p.go")
	workflowFile(t, target, "one\n")
	for name, path := range map[string]string{"p.go": target, "dir": outside, "dangling.go": filepath.Join(outside, "new.go")} {
		if err := os.Symlink(path, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"p.go", "dir/p.go"} {
		if err := runCandidatePatch(t, root, "--- a/"+name+"\n+++ b/"+name+"\n@@ -1 +1 @@\n-one\n+ONE\n"); err == nil {
			t.Fatal(name)
		}
	}
	for _, name := range []string{"dir/new.go", "dangling.go"} {
		if err := runCandidatePatch(t, root, "--- /dev/null\n+++ b/"+name+"\n@@ -0,0 +1 @@\n+ONE\n"); err == nil {
			t.Fatal(name)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "new.go")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Link(target, filepath.Join(root, "hard.go")); err != nil {
		t.Fatal(err)
	}
	if err := runCandidatePatch(t, root, "--- a/hard.go\n+++ b/hard.go\n@@ -1 +1 @@\n-one\n+ONE\n"); err != nil {
		t.Fatal(err)
	}
	if got := string(workflowRead(t, target)); got != "one\n" {
		t.Fatal(got)
	}
}

func TestCandidateGitRename(t *testing.T) {
	const pure = "diff --git a/p.go b/dir/q.go\nsimilarity index 100%\nrename from p.go\nrename to dir/q.go\n"
	for _, tc := range []struct{ patch, want string }{
		{pure, "one\ntwo\n"},
		{strings.Replace(pure, "100%", "50%", 1) + "index abc..def 100644\n--- a/p.go\n+++ b/dir/q.go\n@@ -1 +1 @@\n-one\n+ONE\n", "ONE\ntwo\n"},
	} {
		root := t.TempDir()
		workflowFile(t, filepath.Join(root, "p.go"), "one\ntwo\n")
		if err := runCandidatePatch(t, root, tc.patch); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(root, "p.go")); !os.IsNotExist(err) {
			t.Fatal("old path remains")
		}
		if got := workflowRead(t, filepath.Join(root, "dir", "q.go")); string(got) != tc.want {
			t.Fatal(string(got))
		}
		workflowFile(t, filepath.Join(root, "p.go"), "original")
		if err := runCandidatePatch(t, root, tc.patch); err == nil {
			t.Fatal("overwrote destination")
		}
	}
	for _, path := range []string{"../outside.go", "go.mod", ".git/bad.go", "/bad.go"} {
		root := t.TempDir()
		workflowFile(t, filepath.Join(root, "p.go"), "one")
		if err := runCandidatePatch(t, root, strings.ReplaceAll(pure, "dir/q.go", path)); err == nil {
			t.Fatal(path)
		}
	}
}
