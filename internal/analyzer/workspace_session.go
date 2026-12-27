package analyzer

import (
	"context"
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/tools/go/packages"
)

// WorkspaceSession owns a single in-memory workspace across sequential scans.
// The zero value is ready to use. A nil session performs a one-shot load.
type WorkspaceSession struct {
	inputs   *workspaceInputs
	key      workspaceKey
	packages []*packageFiles
	files    map[string]string
	sizes    types.Sizes
}

type workspaceKey struct {
	inputs           *workspaceInputs
	patterns, policy string
	environment      [sha256.Size]byte
}

func (s *WorkspaceSession) refresh(paths []string, cfg Config, plan ExecutionPlan, req workspaceRequirements) ([]*packageFiles, []string, error) {
	key, ok := s.sessionKey(paths, cfg, plan)
	if !ok {
		*s = WorkspaceSession{}
		return loadWorkspace(paths, cfg.IncludeTests, req)
	}

	// Fingerprint bytes, including files outside the selected packages. Their
	// edits may change package membership or an unselected dependency.
	files, edits := s.scan(key, req)
	if files != nil && key == s.key && len(files) == len(s.files) {
		if pkgs := s.update(edits); pkgs != nil {
			s.packages, s.files = pkgs, files
			return copyPackageRecords(pkgs), nil, nil
		}
	}

	// Never retain a failed, partial or syntax-fallback load. In particular,
	// go/packages owns the diagnostics and fallback semantics on type errors.
	*s = WorkspaceSession{inputs: key.inputs}
	if req.needsTypeInfo {
		req.sizes = &s.sizes
	}
	pkgs, warnings, err := loadWorkspace(paths, cfg.IncludeTests, req)
	if err == nil && len(warnings) == 0 && files != nil && (!req.needsTypeInfo || s.sizes != nil) &&
		key.inputs.current() && reusableWorkspace(req.ctx, pkgs, key, files, req.needsTypeInfo) {
		s.key, s.files, s.packages = key, files, copyPackageRecords(pkgs)
	}
	return pkgs, warnings, err
}

// Overlays and test variants introduce inputs or duplicate type identities
// the session cannot uniquely map back to on-disk files.
func (s *WorkspaceSession) sessionKey(paths []string, cfg Config, plan ExecutionPlan) (workspaceKey, bool) {
	root := workspaceDir(paths)
	patterns, err := workspacePatterns(paths)
	if err != nil || cfg.IncludeTests || os.Getenv("GOPACKAGESDRIVER") != "" ||
		strings.Contains(os.Getenv("GOFLAGS"), "-overlay") || strings.Contains(os.Getenv("GOFLAGS"), "-modfile") {
		return workspaceKey{}, false
	}
	inputs := s.inputsFor(root)
	if inputs == nil {
		return workspaceKey{}, false
	}
	env := os.Environ()
	slices.Sort(env)
	return workspaceKey{
		inputs: inputs, patterns: strings.Join(patterns, "\x00"),
		policy:      newCacheKeyMaterial(cfg, plan, "").digest(),
		environment: sha256.Sum256([]byte(strings.Join(env, "\x00"))),
	}, true
}

func (s *WorkspaceSession) scan(key workspaceKey, req workspaceRequirements) (map[string]string, map[string][]byte) {
	files := make(map[string]string, len(s.files))
	edits := make(map[string][]byte)
	visit := func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == ".cache" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") && d.Name() != "modules.txt" {
			// A new module boundary, assembly file or embed match may
			// affect go list even without changing an existing Go file.
			files[path] = ""
			return nil
		}
		if !d.Type().IsRegular() {
			return fs.ErrInvalid
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		start := time.Now()
		files[path] = fmt.Sprintf("%x", sha256.Sum256(data))
		if req.hashNanos != nil {
			req.hashNanos.Add(time.Since(start).Nanoseconds())
		}
		if key == s.key && files[path] != s.files[path] {
			edits[path] = data
		}
		return nil
	}
	for _, dir := range key.inputs.roots {
		// WalkDir does not follow a symlink root. Never mistake the empty
		// traversal for an unchanged local replacement.
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			return nil, nil
		}
		if err := filepath.WalkDir(dir, visit); err != nil {
			return nil, nil
		}
	}
	if key == s.key {
		for path := range s.files {
			if _, found := files[path]; !found {
				edits[path] = nil
			}
		}
	}
	return files, edits
}

func reusableWorkspace(ctx context.Context, pkgs []*packageFiles, key workspaceKey, files map[string]string, typed bool) bool {
	loaded := workspacePackagePaths(pkgs)
	for _, pkg := range pkgs {
		if key.inputs.controls[pkg.moduleGoMod] == "" || pkg.fset != pkgs[0].fset ||
			typed && (!pkg.typeComplete || pkg.typePkg == nil) {
			return false
		}
		for _, file := range pkg.files {
			path := pkg.fset.PositionFor(file.Pos(), false).Filename
			if files[path] == "" || files[path] != pkg.sourceDigests[file] {
				return false
			}
		}
		// An unselected importer might bridge two selected packages.
		// Rebuilding only part of that chain would split type identities.
		for path := range pkg.typeImports {
			if !loaded[path] && (path == pkg.modulePath || strings.HasPrefix(path, pkg.modulePath+"/")) {
				return false
			}
		}
	}
	return len(pkgs) != 0 && (!typed || len(key.inputs.roots) == 1 || closedSessionGraph(ctx, key, loaded))
}

// A local module can import a selected package and itself be imported by
// another selected package. Export data can omit implementation-only imports.
// Check the complete metadata graph once before retaining such a workspace.
// No dependency syntax or type data is requested by this check.
func closedSessionGraph(ctx context.Context, key workspaceKey, selected map[string]bool) bool {
	config := &packages.Config{
		Context: ctx,
		Dir:     key.inputs.root,
		Mode:    packages.NeedName | packages.NeedImports | packages.NeedDeps,
	}
	roots, err := packages.Load(config, strings.Split(key.patterns, "\x00")...)
	if err != nil || len(roots) == 0 {
		return false
	}
	for pkg := range packages.Postorder(roots) {
		if len(pkg.Errors) > 0 {
			return false
		}
		if selected[pkg.PkgPath] {
			continue
		}
		for _, dep := range pkg.Imports {
			if dep == nil || selected[dep.PkgPath] {
				return false
			}
		}
	}
	return true
}

// File policy rewrites package fields and compacts the slice in place.
// Syntax and type facts stay shared and immutable until a file changes.
func copyPackageRecords(pkgs []*packageFiles) []*packageFiles {
	copies := make([]*packageFiles, len(pkgs))
	for i, pkg := range pkgs {
		record := *pkg
		copies[i] = &record
	}
	return copies
}

func (s *WorkspaceSession) update(edits map[string][]byte) []*packageFiles {
	if len(edits) == 0 {
		return s.packages
	}
	// Keep the positions of unchanged ASTs and export data while dropping
	// superseded token files. Prior scans remain valid after another edit.
	fset := token.NewFileSet()
	s.packages[0].fset.Iterate(func(file *token.File) bool {
		if _, edited := edits[file.Name()]; !edited {
			fset.AddExistingFiles(file)
		}
		return true
	})
	pkgs := copyPackageRecords(s.packages)
	var changed []*packageFiles
	for _, pkg := range pkgs {
		pkg.fset = fset
		dirty := false
		for i, file := range pkg.files {
			path := s.packages[0].fset.PositionFor(file.Pos(), false).Filename
			src, ok := edits[path]
			if !ok {
				continue
			}
			if src == nil {
				return nil
			}
			if !dirty {
				pkg.files = slices.Clone(pkg.files)
				pkg.generated = maps.Clone(pkg.generated)
				pkg.sourceDigests = maps.Clone(pkg.sourceDigests)
				changed = append(changed, pkg)
				dirty = true
			}
			if !replaceSessionFile(pkg, path, src, i) {
				return nil
			}
			delete(edits, path)
		}
	}
	if len(edits) > 0 || s.sizes != nil && !recheckWorkspace(pkgs, changed, s.sizes) {
		return nil
	}
	return pkgs
}

func replaceSessionFile(pkg *packageFiles, path string, src []byte, index int) bool {
	old := pkg.files[index]
	file, err := parser.ParseFile(pkg.fset, path, src, parser.AllErrors|parser.ParseComments)
	if err != nil || file.Name.Name != old.Name.Name || len(file.Imports) != len(old.Imports) ||
		hasBuildDirectives(old) || hasBuildDirectives(file) {
		return false
	}
	for i, spec := range file.Imports {
		if spec.Path.Value != old.Imports[i].Path.Value {
			return false
		}
	}
	pkg.files[index] = file
	delete(pkg.generated, old)
	delete(pkg.sourceDigests, old)
	pkg.generated[file] = ast.IsGenerated(file)
	pkg.sourceDigests[file] = fmt.Sprintf("%x", sha256.Sum256(src))
	return true
}

func hasBuildDirectives(file *ast.File) bool {
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if strings.HasPrefix(comment.Text, "//go:") || strings.Contains(comment.Text, "+build") {
				return true
			}
		}
	}
	return false
}

func recheckWorkspace(pkgs, changed []*packageFiles, sizes types.Sizes) bool {
	targets := typeRebuildTargets(pkgs, changed)
	builder := newFilteredSnapshotBuilder(targets)
	builder.sizes = sizes
	for _, pkg := range targets {
		builder.rebuild(pkg)
		if !pkg.typeComplete {
			return false
		}
		// Future edits, exclusions and dependency cache keys must all
		// resolve imports against this generation's checked packages.
		pkg.typeImports = maps.Clone(pkg.typeImports)
		for _, dep := range pkg.typePkg.Imports() {
			pkg.typeImports[dep.Path()] = dep
		}
	}
	return true
}
