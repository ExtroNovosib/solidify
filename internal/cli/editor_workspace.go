package cli

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

type editorWorkspace struct {
	dir      string
	session  analyzer.WorkspaceSession
	open     map[string]*editorDocument
	findings map[string][]editorFinding
	// Retain the full scan for edit safety, including sites hidden by a
	// baseline or a dirty document in another editor tab.
	sites []analyzer.Issue
}

type editorDocument struct {
	uri     string
	version *int
	text    *string
	dirty   bool
}

func editorPath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || u.User != nil || u.Host != "" && u.Host != "localhost" || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	path := u.Path
	if runtime.GOOS == "windows" && len(path) >= 3 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	path = filepath.FromSlash(path)
	if !filepath.IsAbs(path) {
		return ""
	}
	return filepath.Clean(path)
}

func editorURI(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

func (s *editorServer) initialize(p editorParams) error {
	var paths []string
	for _, folder := range p.WorkspaceFolders {
		paths = append(paths, editorPath(folder.URI))
	}
	if len(paths) == 0 {
		switch {
		case p.RootURI != "":
			paths = append(paths, editorPath(p.RootURI))
		case p.RootPath != "":
			paths = append(paths, filepath.Clean(p.RootPath))
		default:
			cwd, err := os.Getwd()
			if err != nil {
				return err
			}
			paths = append(paths, cwd)
		}
	}
	var roots []*editorWorkspace
	for _, dir := range paths {
		stat, err := os.Stat(dir)
		if !filepath.IsAbs(dir) || err != nil || !stat.IsDir() {
			return fmt.Errorf("expected a local workspace directory, got %q", dir)
		}
		roots = append(roots, &editorWorkspace{dir: dir, open: make(map[string]*editorDocument)})
	}
	s.roots = roots
	return nil
}

func (s *editorServer) workspace(uri string) (*editorWorkspace, string) {
	path := editorPath(uri)
	var best *editorWorkspace
	if filepath.Ext(path) == ".go" {
		for _, root := range s.roots {
			rel, err := filepath.Rel(root.dir, path)
			if err == nil && filepath.IsLocal(rel) && (best == nil || len(root.dir) > len(best.dir)) {
				best = root
			}
		}
	}
	return best, path
}

func (s *editorServer) notify(method string, p editorParams) error {
	td := p.TextDocument
	w, path := s.workspace(td.URI)
	if w == nil {
		return nil
	}
	doc := w.open[path]
	if method != "textDocument/didOpen" && doc == nil {
		return nil
	}
	switch method {
	case "textDocument/didOpen":
		doc = &editorDocument{uri: td.URI, version: td.Version, text: td.Text}
		w.open[path] = doc
	case "textDocument/didChange":
		if td.Version != nil && doc.version != nil && *td.Version <= *doc.version {
			return nil
		}
		wasDirty := doc.dirty
		doc.version, doc.dirty, doc.text = td.Version, true, nil
		if changes := p.ContentChanges; len(changes) > 0 {
			doc.text = changes[len(changes)-1].Text
		}
		if wasDirty {
			return nil
		}
		delete(w.findings, path)
		return s.publish(doc, nil)
	case "textDocument/didSave":
		if p.Text != nil {
			doc.text = p.Text
		}
		doc.dirty = false
	case "textDocument/didClose":
		delete(w.open, path)
		return s.publish(doc, nil)
	default:
		return nil
	}
	return s.refresh(w)
}

func (s *editorServer) publish(doc *editorDocument, findings []editorFinding) error {
	diagnostics := make([]editorObject, 0, len(findings))
	for _, f := range findings {
		diagnostics = append(diagnostics, f.diagnostic())
	}
	params := editorObject{"uri": doc.uri, "diagnostics": diagnostics}
	if doc.version != nil {
		params["version"] = *doc.version
	}
	return s.send(editorObject{"method": "textDocument/publishDiagnostics", "params": params})
}

func (s *editorServer) refresh(w *editorWorkspace) error {
	w.findings = make(map[string][]editorFinding)
	w.sites = nil
	result, err := s.analyze(w)
	if err != nil {
		if sendErr := s.log(1, err.Error()); sendErr != nil {
			return sendErr
		}
	} else {
		for _, warning := range result.warnings {
			if sendErr := s.log(2, warning); sendErr != nil {
				return sendErr
			}
		}
		w.index(result.issues)
	}
	for path, doc := range w.open {
		if err := s.publish(doc, w.findings[path]); err != nil {
			return err
		}
	}
	return nil
}

func (s *editorServer) log(level int, message string) error {
	return s.send(editorObject{"method": "window/logMessage", "params": editorObject{"type": level, "message": "solidlint: " + message}})
}

func (s *editorServer) analyze(w *editorWorkspace) (analysisResult, error) {
	options := s.options
	options.paths, options.session = []string{w.dir}, &w.session
	for _, path := range []*string{&options.configPath, &options.baselinePath, &options.cacheDir} {
		if *path != "" && !filepath.IsAbs(*path) {
			*path = filepath.Join(w.dir, *path)
		}
	}
	policy, err := resolveCheckPolicy(options, s.build)
	if err != nil {
		return analysisResult{}, err
	}
	result, err := executeAnalysis(policy)
	if err != nil {
		return analysisResult{}, err
	}
	w.sites = result.issues
	if options.baselinePath != "" {
		w.sites = slices.Clone(result.issues)
	}
	if applyLegacyBaselineOptions(policy, &result) >= 0 {
		return analysisResult{}, fmt.Errorf("baseline validation failed for %s (see stderr)", options.baselinePath)
	}
	return result, nil
}

func (s *editorServer) symbols(query string) []editorObject {
	var names []string
	index := make(map[string]editorObject)
	for _, w := range s.roots {
		for _, findings := range w.findings {
			for _, f := range findings {
				name := f.issue.Subject
				if !strings.Contains(strings.ToLower(name), strings.ToLower(query)) {
					continue
				}
				key := fmt.Sprintf("%s %s %d %d", name, f.location.URI, f.location.Range.Start.Line, f.location.Range.Start.Character)
				if _, exists := index[key]; !exists {
					names = append(names, key)
					index[key] = editorObject{"name": name, "kind": 13, "location": f.location}
				}
			}
		}
	}
	slices.Sort(names)
	result := make([]editorObject, 0, len(names))
	for _, key := range names {
		result = append(result, index[key])
	}
	return result
}
