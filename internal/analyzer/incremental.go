package analyzer

import (
	"path/filepath"
	"strings"
)

// Only narrow when every changed file and import edge can be accounted for.
// The caller has already checked the revision and the kinds of changes.
func changedPackageScope(pkgs []*packageFiles, files []string) (map[string]bool, string) {
	if files == nil {
		return nil, ""
	}
	owners := make(map[string]*packageFiles)
	loaded := map[string]bool{}
	for _, pkg := range pkgs {
		loaded[pkg.pkgPath] = true
	}
	for _, pkg := range pkgs {
		if !pkg.typeComplete || pkg.typePkg == nil {
			return nil, "changed-from: incomplete type graph, scanning all packages"
		}
		for path := range pkg.typeImports {
			if pkg.modulePath != "" && (path == pkg.modulePath || strings.HasPrefix(path, pkg.modulePath+"/")) && !loaded[path] {
				return nil, "changed-from: partial module import graph, scanning all packages"
			}
		}
		for _, f := range pkg.files {
			name := filepath.Clean(pkg.fset.PositionFor(f.Pos(), false).Filename)
			owners[name] = pkg
		}
	}
	var changed []*packageFiles
	for _, file := range files {
		pkg := owners[filepath.Clean(file)]
		if pkg == nil {
			return nil, "changed-from: unclassified source " + file + ", scanning all packages"
		}
		changed = append(changed, pkg)
	}
	selected := make(map[string]bool)
	for _, pkg := range typeRebuildTargets(pkgs, changed) {
		selected[pkg.pkgPath] = true
	}
	return selected, ""
}
