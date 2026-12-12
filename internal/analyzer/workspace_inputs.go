package analyzer

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"
)

// workspaceInputs describes mutable module roots. Re-resolve the layout when
// a manifest changes, even when the changed file lives outside the target.
type workspaceInputs struct {
	root, work string
	roots      []string
	controls   map[string]string
}

func (s *WorkspaceSession) inputsFor(root string) *workspaceInputs {
	work := workspaceFile(root)
	if in := s.inputs; in != nil && root == in.root && work == in.work && in.current() {
		return in
	}
	in := &workspaceInputs{root: root, work: work, controls: make(map[string]string)}
	if !in.discover() {
		return nil
	}
	s.inputs = in
	return in
}

// WatchInputs includes external module sources and the files governing the
// build. A go.work edit can change the graph without changing its roots.
func (s *WorkspaceSession) WatchInputs(paths []string) (roots, controls []string) {
	if s == nil {
		return nil, nil
	}
	dir := workspaceDir(paths)
	in := s.inputsFor(dir)
	if in == nil {
		return nil, []string{workspaceFile(dir)}
	}
	for path := range in.controls {
		controls = append(controls, path)
	}
	slices.Sort(controls)
	return slices.Clone(in.roots), controls
}

func workspaceFile(root string) string {
	switch path := os.Getenv("GOWORK"); path {
	case "off":
		return ""
	case "", "auto":
		for dir := root; ; dir = filepath.Dir(dir) {
			candidate := filepath.Join(dir, "go.work")
			if fileExists(candidate) {
				return candidate
			}
			if dir == filepath.Dir(dir) {
				return ""
			}
		}
	default:
		return path
	}
}

func (in *workspaceInputs) current() bool {
	for path, previous := range in.controls {
		digest, err := fileContentDigest(path)
		if err != nil && !os.IsNotExist(err) || digest != previous {
			return false
		}
	}
	return true
}

func (in *workspaceInputs) track(path string) bool {
	digest, err := fileContentDigest(path)
	in.controls[path] = digest
	return err == nil || os.IsNotExist(err)
}

func (in *workspaceInputs) discover() bool {
	if !in.trackGoEnvironment() {
		return false
	}
	modules := []string{in.root}
	if in.work != "" {
		vendor := filepath.Join(filepath.Dir(in.work), "vendor", "modules.txt")
		if !in.track(in.work) || !in.track(in.work+".sum") || !in.track(vendor) || fileExists(vendor) {
			return false
		}
		work, ok := readModuleLayout("work", in.work)
		if !ok {
			return false
		}
		modules = nil
		for _, use := range work.Use {
			modules = append(modules, moduleDir(in.work, use.DiskPath))
		}
		in.addReplacements(in.work, work)
	}
	for _, dir := range modules {
		mod := filepath.Join(dir, "go.mod")
		data, err := os.ReadFile(mod)
		if err != nil {
			return false
		}
		if bytes.Contains(data, []byte("replace")) {
			layout, ok := readModuleLayout("mod", mod)
			if !ok {
				return false
			}
			in.addReplacements(mod, layout)
		}
		in.roots = append(in.roots, dir)
	}
	slices.Sort(in.roots)
	in.roots = slices.Compact(in.roots)
	for _, dir := range in.roots {
		mod := filepath.Join(dir, "go.mod")
		if dir == filepath.Dir(dir) || !fileExists(mod) || !in.track(mod) || !in.track(filepath.Join(dir, "go.sum")) {
			return false
		}
	}
	return len(in.roots) != 0
}

// Settings written by go env -w can change between scans even if the
// process environment did not change.
func (in *workspaceInputs) trackGoEnvironment() bool {
	path := os.Getenv("GOENV")
	if path == "off" {
		return true
	}
	if path == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return false
		}
		path = filepath.Join(dir, "go", "env")
	}
	if !in.track(path) {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return os.IsNotExist(err)
	}
	for _, unsupported := range []string{"-overlay", "-modfile", "GOWORK=", "GOPACKAGESDRIVER="} {
		if bytes.Contains(data, []byte(unsupported)) {
			return false
		}
	}
	return true
}

type moduleLayout struct {
	Use     []struct{ DiskPath string }
	Replace []struct {
		New struct{ Path, Version string }
	}
}

// The Go command parses quoted paths, grouped directives and replacements.
// With -json and no edit flags it only prints the existing file.
func readModuleLayout(kind, path string) (moduleLayout, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", kind, "edit", "-json", path)
	cmd.Dir = filepath.Dir(path)
	out, err := cmd.Output()
	var layout moduleLayout
	if err != nil || json.Unmarshal(out, &layout) != nil {
		return moduleLayout{}, false
	}
	return layout, true
}

func (in *workspaceInputs) addReplacements(path string, layout moduleLayout) {
	for _, repl := range layout.Replace {
		if repl.New.Version == "" {
			in.roots = append(in.roots, moduleDir(path, repl.New.Path))
		}
	}
}

func moduleDir(manifest, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(filepath.Dir(manifest), path)
}
