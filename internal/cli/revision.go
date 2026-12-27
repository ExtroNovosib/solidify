package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type revision struct {
	root, commit string
}

func git(dir string, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(context.Background(), "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

func targetDir(path string) string {
	dir := filepath.Clean(strings.TrimSuffix(filepath.ToSlash(path), "/..."))
	if strings.HasSuffix(dir, ".go") {
		dir = filepath.Dir(dir)
	}
	return dir
}

func resolveRevision(paths []string, ref string) (revision, error) {
	root, err := git(targetDir(paths[0]), nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return revision{}, err
	}
	root = strings.TrimRight(root, "\r\n")
	// Git can expand symlinks or Windows short names such as RUNNER~1.
	// Keep the loader's spelling only when both paths name the same root.
	if prefix, prefixErr := git(targetDir(paths[0]), nil, "rev-parse", "--show-prefix"); prefixErr == nil {
		if logical, e := filepath.Abs(targetDir(paths[0])); e == nil {
			for range strings.FieldsFunc(strings.TrimSpace(prefix), func(r rune) bool { return r == '/' }) {
				logical = filepath.Dir(logical)
			}
			gitRoot, gitErr := os.Stat(root)
			localRoot, localErr := os.Stat(logical)
			if gitErr == nil && localErr == nil && os.SameFile(gitRoot, localRoot) {
				root = logical
			}
		}
	}
	for _, path := range paths {
		abs, absErr := filepath.Abs(targetDir(path))
		rel, relErr := filepath.Rel(root, abs)
		if absErr != nil || relErr != nil || !filepath.IsLocal(rel) {
			return revision{}, fmt.Errorf("target %q must be within %s", path, root)
		}
	}
	hash, err := git(root, nil, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return revision{}, err
	}
	return revision{root: root, commit: strings.TrimSpace(hash)}, nil
}

func changedSources(opts checkOptions) ([]string, string) {
	if opts.baselinePath != "" {
		return nil, "baseline freshness requires complete results"
	}
	rev, err := resolveRevision(opts.paths, opts.changedFrom)
	if err != nil {
		return nil, err.Error()
	}
	tracked, err := git(rev.root, nil, "diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", rev.commit, "--")
	if err != nil {
		return nil, err.Error()
	}
	others, err := git(rev.root, nil, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err.Error()
	}
	files := []string{}
	for _, rel := range strings.Split(tracked+others, "\x00") {
		if rel == "" {
			continue
		}
		file := filepath.Join(rev.root, rel)
		if !strings.HasSuffix(rel, ".go") {
			return nil, "non-Go input changed: " + rel
		}
		info, statErr := os.Lstat(file)
		if statErr != nil || !info.Mode().IsRegular() {
			return nil, "source removed or replaced: " + rel
		}
		data, readErr := os.ReadFile(file)
		if readErr != nil || hasBuildTags(string(data)) {
			return nil, "build constraints or unreadable source: " + rel
		}
		files = append(files, file)
	}
	if tracked != "" {
		patch, diffErr := git(rev.root, nil, "diff", "--no-ext-diff", "--no-textconv", "-U0", rev.commit, "--", "*.go")
		if diffErr != nil || hasBuildTags(patch) {
			return nil, "build constraints changed or could not be verified"
		}
	}
	return files, ""
}

func hasBuildTags(s string) bool {
	return strings.Contains(s, "//go:build") || strings.Contains(s, "// +build")
}

// Populate a disposable directory using a private index. Neither the user's
// index, branch, nor any uncommitted changes are touched.
func (r revision) snapshot(tmp string, paths []string) ([]string, error) {
	root := filepath.Join(tmp, "source")
	if err := os.Mkdir(root, 0700); err != nil {
		return nil, err
	}
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(tmp, "index"), "GIT_WORK_TREE=" + root}
	if _, err := git(r.root, env, "read-tree", r.commit); err != nil {
		return nil, err
	}
	if _, err := git(r.root, env, "checkout-index", "--all", "--prefix="+filepath.ToSlash(root)+"/"); err != nil {
		return nil, err
	}
	var targets []string
	for _, path := range paths {
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(r.root, abs)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, fmt.Errorf("cannot map %q to comparison revision", path)
		}
		target := filepath.Join(root, rel)
		if _, err := os.Stat(strings.TrimSuffix(filepath.ToSlash(target), "/...")); os.IsNotExist(err) {
			continue
		}
		targets = append(targets, target)
	}
	return targets, nil
}

func comparisonFingerprints(policy checkPolicy) (map[string]bool, error) {
	rev, err := resolveRevision(policy.options.paths, policy.options.newFrom)
	if err != nil {
		return nil, err
	}
	cache := baseCache(rev, policy)
	if keys, hit := cache.read(); hit {
		if policy.config.CacheDiagnostics {
			fmt.Fprintln(os.Stderr, "solidlint: comparison cache hit", rev.commit)
		}
		return keys, nil
	}
	tmp, err := os.MkdirTemp("", "solidlint-base-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	paths, err := rev.snapshot(tmp, policy.options.paths)
	if err != nil || len(paths) == 0 {
		return nil, err
	}
	policy.options.session = nil
	policy.options.paths = paths
	policy.options.newFrom = ""
	policy.options.agentOut = ""
	policy.options.timings = false
	policy.config.CacheEnabled = false
	base, err := executeAnalysis(policy)
	if err != nil {
		return nil, err
	}
	if len(base.warnings) > 0 {
		return nil, fmt.Errorf("incomplete base analysis: %s", strings.Join(base.warnings, ", "))
	}
	existing := make(map[string]bool, len(base.issues))
	keys := make([]string, 0, len(base.issues))
	for _, issue := range base.issues {
		id := issue.Fingerprint()
		keys = append(keys, id)
		existing[id] = true
	}
	if cache.path != "" && selfContainedBase(filepath.Join(tmp, "source")) {
		cache.store(keys)
	}
	return existing, nil
}

func restrictNewFindings(policy checkPolicy, result *analysisResult) error {
	if policy.options.newFrom == "" {
		return nil
	}
	existing, err := comparisonFingerprints(policy)
	if err != nil {
		return fmt.Errorf("-new-from %s: %w", policy.options.newFrom, err)
	}
	for _, entry := range result.expired {
		delete(existing, entry)
	}
	result.issues = filterBaseline(result.issues, existing)
	return nil
}
