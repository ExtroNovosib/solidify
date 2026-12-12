package analyzer

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/types"
	"hash"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Bump the version when cache-key semantics change so entries produced by an
// older solidlint cannot be reused with the new analyzer.
const cacheVersion = "solidlint-cache-v12"

type packageCache struct {
	root        string
	config      string
	version     string
	workspace   map[string]bool // package paths loaded for this run
	hits        atomic.Int64
	misses      atomic.Int64
	stale       atomic.Int64
	corrupt     atomic.Int64
	hashNanos   atomic.Int64
	loadNanos   atomic.Int64
	sourceReads atomic.Int64
	apiCount    atomic.Int64
	hashes      sync.Map
	apiDigests  sync.Map
	moduleKeys  sync.Map
}

// newPackageCache keys entries by the policy in cacheKeyMaterial and the
// running build. workspace lists the package paths loaded for this run; their
// importers keep exported-API dependency keys because they change in place.
func newPackageCache(root string, cfg Config, plan ExecutionPlan, workspace map[string]bool) *packageCache {
	root = filepath.Clean(root)
	return &packageCache{
		root:      root,
		config:    newCacheKeyMaterial(cfg, plan, executableDigest(root)).digest(),
		version:   cfg.ToolVersion,
		workspace: workspace,
	}
}

// workspacePackagePaths returns the package paths loaded for a run.
func workspacePackagePaths(pkgs []*packageFiles) map[string]bool {
	paths := make(map[string]bool, len(pkgs))
	for _, pkg := range pkgs {
		if pkg != nil && pkg.pkgPath != "" {
			paths[pkg.pkgPath] = true
		}
	}
	return paths
}

func (c *packageCache) load(pkg *packageFiles, checkID CheckID) ([]Issue, bool) {
	if c == nil || pkg == nil {
		return nil, false
	}
	path := c.entryPath(pkg, checkID)
	loadStart := time.Now()
	defer func() {
		c.loadNanos.Add(time.Since(loadStart).Nanoseconds())
	}()
	data, err := os.ReadFile(path)
	if err != nil {
		c.misses.Add(1)
		return nil, false
	}
	var entry struct {
		Version string        `json:"version"`
		Hash    string        `json:"hash"`
		Issues  []cachedIssue `json:"issues"`
	}
	if err := json.Unmarshal(data, &entry); err != nil || entry.Version != cacheVersion || entry.Hash != c.packageHash(pkg) {
		c.misses.Add(1)
		if err != nil {
			c.corrupt.Add(1)
		} else {
			c.stale.Add(1)
		}
		return nil, false
	}
	c.hits.Add(1)
	issues := make([]Issue, 0, len(entry.Issues))
	for _, cached := range entry.Issues {
		issue := cached.Issue
		issue.analysisRoot = pkg.analysisRoot
		issues = append(issues, issue)
	}
	return issues, true
}

func (c *packageCache) diagnostics() string {
	if c == nil {
		return ""
	}
	hashMs := float64(c.hashNanos.Load()) / 1e6
	loadMs := float64(c.loadNanos.Load()) / 1e6
	return fmt.Sprintf(
		"cache location=%s version=%s hits=%d misses=%d invalidations=%d corrupt=%d source_reads=%d api_digests=%d hash_time_ms=%.2f load_time_ms=%.2f",
		c.root, c.version, c.hits.Load(), c.misses.Load(), c.stale.Load(), c.corrupt.Load(), c.sourceReads.Load(), c.apiCount.Load(), hashMs, loadMs,
	)
}

func (c *packageCache) store(pkg *packageFiles, checkID CheckID, issues []Issue) {
	if c == nil || pkg == nil {
		return
	}
	c.storeEntry(c.entryPath(pkg, checkID), c.packageHash(pkg), issues)
}

func (c *packageCache) storeEntry(path, hash string, issues []Issue) {
	cached := make([]cachedIssue, 0, len(issues))
	for _, issue := range issues {
		cached = append(cached, cachedIssue{Issue: issue})
	}
	entry := struct {
		Version string        `json:"version"`
		Hash    string        `json:"hash"`
		Issues  []cachedIssue `json:"issues"`
	}{cacheVersion, hash, cached}
	data, err := json.Marshal(entry)
	if err != nil {
		return
	}
	// No fsync: a torn or empty entry fails decoding or hash validation and is
	// recomputed, while syncing every entry dominated cold-cache runs.
	writeFileAtomically(path, data)
}

type cachedIssue struct {
	Issue Issue `json:"issue"`
}

func (c *packageCache) entryPath(pkg *packageFiles, checkID CheckID) string {
	key := strings.NewReplacer("/", "_", "\\", "_").Replace(pkg.pkgPath)
	if key == "" {
		key = strings.NewReplacer("/", "_", "\\", "_").Replace(pkg.dir)
	}
	return filepath.Join(c.root, "entries", c.config, string(checkID), key+".json")
}

func (c *packageCache) loadProgram(pkgs []*packageFiles, group ExecutionGroup) ([]Issue, bool) {
	if c == nil {
		return nil, false
	}
	path := c.programEntryPath(group)
	loadStart := time.Now()
	defer func() { c.loadNanos.Add(time.Since(loadStart).Nanoseconds()) }()
	data, err := os.ReadFile(path)
	if err != nil {
		c.misses.Add(1)
		return nil, false
	}
	var entry struct {
		Version string        `json:"version"`
		Hash    string        `json:"hash"`
		Issues  []cachedIssue `json:"issues"`
	}
	if err := json.Unmarshal(data, &entry); err != nil || entry.Version != cacheVersion || entry.Hash != c.programHash(pkgs) {
		c.misses.Add(1)
		if err != nil {
			c.corrupt.Add(1)
		} else {
			c.stale.Add(1)
		}
		return nil, false
	}
	c.hits.Add(1)
	issues := make([]Issue, 0, len(entry.Issues))
	for _, cached := range entry.Issues {
		issues = append(issues, cached.Issue)
	}
	return issues, true
}

func (c *packageCache) storeProgram(pkgs []*packageFiles, group ExecutionGroup, issues []Issue) {
	if c == nil {
		return
	}
	c.storeEntry(c.programEntryPath(group), c.programHash(pkgs), issues)
}

func (c *packageCache) programEntryPath(group ExecutionGroup) string {
	return filepath.Join(c.root, "entries", c.config, "program", group.Name+".json")
}

func (c *packageCache) programHash(pkgs []*packageFiles) string {
	h := sha256.New()
	ordered := append([]*packageFiles(nil), pkgs...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].pkgPath < ordered[j].pkgPath })
	for _, pkg := range ordered {
		h.Write([]byte(c.packageHash(pkg)))
		h.Write([]byte{0})
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (c *packageCache) packageHash(pkg *packageFiles) string {
	return sharedDigest(&c.hashes, pkg, func() string { return c.computePackageHash(pkg) })
}

// Publish the computation before doing any work. Independent keys still run
// concurrently, even when several runner groups request one package.
func sharedDigest(memo *sync.Map, key any, compute func() string) string {
	if ready, ok := memo.Load(key); ok {
		return ready.(func() string)()
	}
	ready, _ := memo.LoadOrStore(key, sync.OnceValue(compute))
	return ready.(func() string)()
}

func (c *packageCache) computePackageHash(pkg *packageFiles) string {
	hashStart := time.Now()
	defer func() {
		c.hashNanos.Add(time.Since(hashStart).Nanoseconds())
	}()
	h := sha256.New()
	h.Write([]byte(pkg.pkgPath))
	h.Write([]byte{0})
	h.Write([]byte(pkg.modulePath))
	h.Write([]byte{0})
	h.Write([]byte(c.dependencyAPIDigest(pkg)))
	h.Write([]byte{0})
	c.writeSourceDigests(h, pkg, pkg.files)
	// Generated and excluded files are not analyzed, but their declarations
	// can still shape the package's type information.
	h.Write([]byte("removed\x00"))
	c.writeSourceDigests(h, pkg, pkg.removedFiles)
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (c *packageCache) writeSourceDigests(h hash.Hash, pkg *packageFiles, files []*ast.File) {
	files = append([]*ast.File(nil), files...)
	sort.Slice(files, func(i, j int) bool {
		return pkg.fset.Position(files[i].Pos()).Filename < pkg.fset.Position(files[j].Pos()).Filename
	})
	for _, file := range files {
		name := pkg.fset.Position(file.Pos()).Filename
		h.Write([]byte(PortablePath(pkg.analysisRoot, name)))
		h.Write([]byte{0})
		if pkg.generated[file] {
			h.Write([]byte("generated"))
		}
		h.Write([]byte{0})
		if digest, found := pkg.sourceDigests[file]; found {
			h.Write([]byte(digest))
		} else if digest, err := c.sourceDigest(name); err == nil {
			h.Write([]byte(digest))
		} else {
			// Keep the fallback deterministic for virtual or deleted files. A
			// later successful read will produce a different hash and refresh the
			// cache entry.
			h.Write([]byte("unreadable-source"))
			h.Write([]byte(err.Error()))
		}
		h.Write([]byte{0})
	}
}

func (c *packageCache) sourceDigest(filename string) (string, error) {
	c.sourceReads.Add(1)
	return fileContentDigest(filename)
}

func fileContentDigest(filename string) (string, error) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum[:]), nil
}

func (c *packageCache) dependencyAPIDigest(pkg *packageFiles) string {
	h := sha256.New()
	paths := append(append([]string(nil), pkg.imports...), importsFromSyntax(pkg.removedFiles)...)
	sort.Strings(paths)
	paths = uniqueStrings(paths)
	for _, path := range paths {
		h.Write([]byte(path))
		h.Write([]byte{0})
		switch kind, key := c.classifyImport(pkg, path); kind {
		case importKeyStdlib:
			h.Write([]byte("stdlib:" + key))
			h.Write([]byte{0})
		case importKeyPinned:
			h.Write([]byte("module:" + key))
			h.Write([]byte{0})
		case importKeyAPI:
			imported := pkg.typeImports[path]
			if imported == nil {
				continue
			}
			h.Write([]byte(c.importedAPIDigest(imported)))
			h.Write([]byte{0})
		}
	}
	h.Write([]byte(pkg.dependencyFacts))
	return fmt.Sprintf("%x", h.Sum(nil))
}

// importedAPIDigest summarizes an imported package's exported API once per
// run; many analyzed packages share the same imports.
func (c *packageCache) importedAPIDigest(imported *types.Package) string {
	return sharedDigest(&c.apiDigests, imported, func() string { return c.computeAPIDigest(imported) })
}

func (c *packageCache) computeAPIDigest(imported *types.Package) string {
	c.apiCount.Add(1)
	h := sha256.New()
	names := append([]string(nil), imported.Scope().Names()...)
	sort.Strings(names)
	for _, name := range names {
		object := imported.Scope().Lookup(name)
		h.Write([]byte(name))
		h.Write([]byte{'='})
		if object != nil {
			h.Write([]byte(types.ObjectString(object, func(owner *types.Package) string { return owner.Path() })))
			writeNamedTypeMethodSets(h, object)
		}
		h.Write([]byte{0})
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// writeNamedTypeMethodSets includes both method sets because ObjectString for a
// type declaration deliberately omits methods. A method-only change in a
// dependency can otherwise leave a package cache entry valid even when a typed
// check, such as concrete-dependency, reaches a different conclusion.
func writeNamedTypeMethodSets(h interface{ Write([]byte) (int, error) }, object types.Object) {
	typeName, ok := object.(*types.TypeName)
	if !ok {
		return
	}
	named, ok := types.Unalias(typeName.Type()).(*types.Named)
	if !ok {
		return
	}
	for _, candidate := range []types.Type{named, types.NewPointer(named)} {
		methods := types.NewMethodSet(candidate)
		for index := 0; index < methods.Len(); index++ {
			selection := methods.At(index)
			_, _ = h.Write([]byte(types.ObjectString(selection.Obj(), func(owner *types.Package) string { return owner.Path() })))
			_, _ = h.Write([]byte{0})
		}
		_, _ = h.Write([]byte{0})
	}
}
