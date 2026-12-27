package analyzer

import (
	"errors"
	"os"
	"path/filepath"
)

// ReviewWorkspace keeps local roots out of the saved review. A workspace can
// span multiple modules even when the canonical scan has a single analysis root.
type ReviewWorkspace struct {
	Dir     string
	Modules map[string]string
	roots   map[string]string
	root    string
}

func DescribeReviewWorkspace(pkgs []*packageFiles, targets []string) ReviewWorkspace {
	w := ReviewWorkspace{Dir: workspaceDir(targets), root: canonicalRoot(pkgs), Modules: make(map[string]string, len(pkgs)), roots: map[string]string{}}
	for _, pkg := range pkgs {
		w.Modules[pkg.pkgPath] = pkg.modulePath
		if pkg.moduleGoMod != "" && pkg.modulePath != "" {
			w.roots[filepath.Dir(pkg.moduleGoMod)] = pkg.modulePath
		}
	}
	return w
}

// Path projects a canonical path for display only. Do not feed this path
// back into v4 fingerprints, baseline comparisons or canonical JSON.
func (w ReviewWorkspace) Path(name string) string {
	file := filepath.FromSlash(name)
	if !filepath.IsAbs(file) {
		if len(w.roots) < 2 {
			return name
		}
		file = filepath.Join(w.root, file)
	}
	// Walk upwards to prefer the innermost module in nested workspaces.
	for dir := file; ; dir = filepath.Dir(dir) {
		if module, ok := w.roots[dir]; ok {
			if dir == file {
				return module
			}
			return module + "/" + PortablePath(dir, file)
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	return fingerprintPath(w.root, file)
}

// SourceKey matches a physical file to its key in the review source map.
func (w ReviewWorkspace) SourceKey(path string) string {
	return w.Path(PortablePath(w.root, path))
}

// ReviewSources uses the same file universe as the loader. Files excluded
// before a check ran are marked separately from genuinely absent sources.
func (w ReviewWorkspace) ReviewSources(pkgs []*packageFiles, cfg Config) (map[string]string, error) {
	sources := map[string]string{}
	dirs := map[string]bool{}
	for _, p := range pkgs {
		dirs[p.dir] = true
		for _, file := range p.files {
			path := p.fset.PositionFor(file.Pos(), false).Filename
			name := w.SourceKey(path)
			if p.generated[file] || fileExcluded(p, file, cfg.ExcludedFiles) {
				name = "excluded:" + name
			}
			sum, err := fileContentDigest(path)
			if err != nil {
				return nil, err
			}
			sources[name] = sum
		}
		if p.moduleGoMod != "" {
			for _, path := range []string{p.moduleGoMod, filepath.Join(filepath.Dir(p.moduleGoMod), "go.sum")} {
				name := w.Path(path)
				if _, ok := sources[name]; ok {
					continue
				}
				sum, err := fileContentDigest(path)
				if path != p.moduleGoMod && errors.Is(err, os.ErrNotExist) {
					continue
				}
				if err != nil {
					return nil, err
				}
				sources[name] = sum
			}
		}
	}
	for dir := range dirs {
		if err := w.markOmittedSources(dir, sources); err != nil {
			return nil, err
		}
	}
	return sources, nil
}

// Go removes files with unsatisfied build constraints before producing ASTs.
// A file that still exists on disk cannot be treated as a verified deletion.
func (w ReviewWorkspace) markOmittedSources(dir string, sources map[string]string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || filepath.Ext(entry.Name()) != ".go" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		name := w.SourceKey(path)
		if sources[name] != "" || sources["excluded:"+name] != "" {
			continue
		}
		sum, err := fileContentDigest(path)
		if err != nil {
			return err
		}
		sources["excluded:"+name] = sum
	}
	return nil
}
