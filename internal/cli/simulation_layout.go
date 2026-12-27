package cli

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Only the trusted starting manifests may add roots to the copy. A patch
// never authorizes reading another directory on the host.
type simulationLayout struct {
	root, work, anchor string
	modules            []string
	roots              []string
}

type manifestVersion struct{ Path, Version string }
type localManifest struct {
	Use     []struct{ DiskPath string }
	Replace []struct{ Old, New manifestVersion }
}

func editManifest(ctx context.Context, path string, args ...string) ([]byte, error) {
	kind := "mod"
	if filepath.Base(path) == "go.work" {
		kind = "work"
	}
	flags := append([]string{kind, "edit"}, args...)
	cmd := exec.CommandContext(ctx, "go", append(flags, path)...)
	cmd.Dir = filepath.Dir(path)
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off")
	return cmd.Output()
}

func readManifest(ctx context.Context, path string) (localManifest, error) {
	var m localManifest
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return m, fmt.Errorf("missing or unsafe module or local replacement %q", path)
	}
	data, err := editManifest(ctx, path, "-json")
	if err != nil {
		return m, fmt.Errorf("parse %s: %w", filepath.Base(path), err)
	}
	err = json.Unmarshal(data, &m)
	return m, err
}

func localRoot(file, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(filepath.Dir(file), path)
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

func discoverSimulation(ctx context.Context, root, work string) (simulationLayout, error) {
	l := simulationLayout{root: root, anchor: root, modules: []string{root}}
	roots := map[string]bool{}
	addReplacements := func(file string, m localManifest) {
		for _, r := range m.Replace {
			if r.New.Version == "" {
				roots[localRoot(file, r.New.Path)] = true
			}
		}
	}
	if work != "" && work != "off" {
		l.work = work
		m, err := readManifest(ctx, work)
		if err != nil {
			return l, err
		}
		l.modules = nil
		for _, use := range m.Use {
			l.modules = append(l.modules, localRoot(work, use.DiskPath))
		}
		if len(l.modules) == 0 {
			return l, errors.New("empty workspace")
		}
		addReplacements(work, m)
		l.root = filepath.Dir(work)
		l.anchor = l.root
	}
	for _, dir := range l.modules {
		path := filepath.Join(dir, "go.mod")
		m, err := readManifest(ctx, path)
		if err != nil {
			return l, err
		}
		roots[dir] = true
		addReplacements(path, m)
	}
	l.roots = slices.Sorted(maps.Keys(roots))
	for _, dir := range l.roots {
		info, err := os.Lstat(filepath.Join(dir, "go.mod"))
		if dir == filepath.Dir(dir) || err != nil || !info.Mode().IsRegular() {
			return l, fmt.Errorf("missing local replacement module %q", dir)
		}
		for !within(l.anchor, dir) {
			if l.anchor == filepath.Dir(l.anchor) {
				return l, errors.New("workspace modules span volumes")
			}
			l.anchor = filepath.Dir(l.anchor)
		}
	}
	return l, nil
}

func (l simulationLayout) mapped(base, path string) string {
	if base == "" || path == "" {
		return path
	}
	rel, _ := filepath.Rel(l.anchor, path)
	return filepath.Join(base, rel)
}

func (l simulationLayout) copy(ctx context.Context, base string) error {
	for i, dir := range l.roots {
		if within(dir, base) {
			return errors.New("temporary directory inside module")
		}
		if slices.ContainsFunc(l.roots[:i], func(parent string) bool { return within(parent, dir) }) {
			continue
		}
		dest := l.mapped(base, dir)
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			return err
		}
		if err := copySimulation(ctx, dir, dest); err != nil {
			return err
		}
	}
	if l.work != "" && !slices.ContainsFunc(l.roots, func(dir string) bool { return within(dir, l.work) }) {
		dst := l.mapped(base, l.work)
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return err
		}
		if err := copySimulationFile(l.work, dst); err != nil {
			return err
		}
		if info, err := os.Lstat(l.work + ".sum"); err == nil {
			if !info.Mode().IsRegular() {
				return errors.New("unsafe workspace checksum file")
			}
			return copySimulationFile(l.work+".sum", dst+".sum")
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// Include work files and mutable dependencies even when no package from
// those modules is selected. Never serialize host paths in the source map.
func (l simulationLayout) digest(base string) (string, error) {
	h := sha256.New()
	add := func(key, path string) error {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(h, "%q:%x\n", key, sha256.Sum256(data))
		return nil
	}
	if l.work != "" {
		path := l.mapped(base, l.work)
		if err := add("go.work", path); err != nil {
			return "", err
		}
		if err := add("go.work.sum", path+".sum"); err != nil && !os.IsNotExist(err) {
			return "", err
		}
	}
	for i, dir := range l.roots {
		root := l.mapped(base, dir)
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if path != root && (d.Name() == ".git" || d.Name() == ".cache") {
					return filepath.SkipDir
				}
				return nil
			}
			if !isModuleManifest(path) && !strings.HasSuffix(path, ".go") {
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			return add(fmt.Sprintf("%d/%s", i, filepath.ToSlash(rel)), path)
		})
		if err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func snapshotLayout(dir string, sources map[string]string) error {
	settings, err := goBuildSettings(dir)
	if err != nil {
		return err
	}
	work := settings["GOWORK"]
	if work == "" || work == "off" {
		data, e := os.ReadFile(filepath.Join(dir, "go.mod"))
		if e != nil || !strings.Contains(string(data), "replace") {
			return nil
		}
	}
	l, err := discoverSimulation(context.Background(), dir, work)
	if err != nil {
		return err
	}
	return l.bind("", sources)
}

func (l simulationLayout) bind(base string, sources map[string]string) error {
	if l.work == "" && len(l.roots) == 1 {
		return nil
	}
	sum, err := l.digest(base)
	if err == nil {
		sources["workspace:local-inputs"] = sum
	}
	return err
}

// Validate every path before loading a candidate. Absolute paths in the
// original manifest are rebound only to known, already copied modules.
func (l simulationLayout) prepare(ctx context.Context, base string) (map[string]string, error) {
	manifests := []string{}
	if l.work != "" {
		manifests = append(manifests, l.work)
	}
	for _, dir := range l.modules {
		manifests = append(manifests, filepath.Join(dir, "go.mod"))
	}
	sums := map[string]string{}
	for _, original := range manifests {
		file := l.mapped(base, original)
		m, err := readManifest(ctx, file)
		if err != nil {
			return nil, err
		}
		edits, err := l.rebindPaths(base, original, file, m)
		if err != nil {
			return nil, err
		}
		if len(edits) == 0 {
			continue
		}
		prior, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		if _, err = editManifest(ctx, file, edits...); err != nil {
			return nil, err
		}
		after, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		sums[fmt.Sprintf("%x", sha256.Sum256(after))] = fmt.Sprintf("%x", sha256.Sum256(prior))
	}
	return sums, nil
}

func (l simulationLayout) rebindPaths(base, original, file string, m localManifest) ([]string, error) {
	var edits []string
	check := func(path string) (string, error) {
		dir := localRoot(original, path)
		if !slices.Contains(l.roots, dir) {
			return "", errors.New("local replacement outside copied modules")
		}
		dest := l.mapped(base, dir)
		if !filepath.IsAbs(path) && localRoot(file, path) != dest {
			return "", errors.New("local path escapes simulation")
		}
		return dest, nil
	}
	for _, u := range m.Use {
		dest, e := check(u.DiskPath)
		if e != nil {
			return nil, e
		}
		if filepath.IsAbs(u.DiskPath) {
			edits = append(edits, "-dropuse="+u.DiskPath, "-use="+dest)
		}
	}
	for _, r := range m.Replace {
		if r.New.Version != "" {
			continue
		}
		dest, e := check(r.New.Path)
		if e != nil {
			return nil, e
		}
		if filepath.IsAbs(r.New.Path) {
			old := r.Old.Path
			if r.Old.Version != "" {
				old += "@" + r.Old.Version
			}
			edits = append(edits, "-replace="+old+"="+dest)
		}
	}
	return edits, nil
}
