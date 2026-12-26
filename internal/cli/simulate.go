package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/report"
)

type simulation struct {
	Candidate string               `json:"candidate"`
	Error     string               `json:"error,omitempty"`
	Result    *report.Verification `json:"result,omitempty"`
}

func runSimulation(p checkPolicy, build BuildInfo, before report.Snapshot) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	outcomes, err := simulate(ctx, p, build, before)
	if err != nil {
		return configUsageError(err.Error())
	}
	code := 0
	for _, o := range outcomes {
		if o.Error != "" {
			code = 2
		} else if o.Result.Verdict != "PASS" && code == 0 {
			code = 1
		}
		if p.options.format == "json" {
			continue
		}
		fmt.Printf("Candidate %q\n", o.Candidate)
		if o.Error != "" {
			fmt.Printf("  unavailable: %q\n", o.Error)
			continue
		}
		printVerification(*o.Result)
	}
	if p.options.format == "json" {
		if encodeCommandJSON(map[string]any{"schemaVersion": 1, "candidates": outcomes}) != 0 {
			return 2
		}
	}
	return code
}

func simulate(ctx context.Context, p checkPolicy, build BuildInfo, before report.Snapshot) ([]simulation, error) {
	root, err := simulationRoot(p.options.paths[0])
	if err != nil {
		return nil, err
	}
	// Copy once, including local edits. No Git operations or project scripts.
	temp, err := os.MkdirTemp("", "solidlint-simulate-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(temp) }()
	if rel, e := filepath.Rel(root, temp); e == nil && filepath.IsLocal(rel) {
		return nil, errors.New("temporary directory inside simulation root")
	}
	base := filepath.Join(temp, "original")
	if err = copySimulation(ctx, root, base); err != nil {
		return nil, err
	}
	if err = validateSimulationInputs(ctx, base); err != nil {
		return nil, err
	}
	clone, err := simulationPolicy(p, root, base)
	if err != nil {
		return nil, err
	}
	copied, err := captureSnapshot(clone, build)
	if err != nil {
		return nil, fmt.Errorf("cannot reproduce starting inputs in isolation: %w", err)
	}
	if err = matchStartingPoint(before, copied); err != nil {
		return nil, err
	}
	return simulateAlternatives(ctx, base, temp, root, p, build, before)
}

func simulateAlternatives(ctx context.Context, base, temp, root string, p checkPolicy, build BuildInfo, before report.Snapshot) ([]simulation, error) {
	var outcomes []simulation
	for n, file := range p.options.candidates {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dir := filepath.Join(temp, fmt.Sprintf("candidate-%d", n))
		outcome := simulation{Candidate: file}
		v, e := simulateOne(ctx, base, dir, file, p, root, build, before)
		if e != nil {
			outcome.Error = e.Error()
		} else {
			outcome.Result = &v
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes, ctx.Err()
}

func simulationRoot(target string) (string, error) {
	driver := os.Getenv("GOPACKAGESDRIVER")
	_, lookupErr := exec.LookPath("gopackagesdriver")
	if driver != "off" && (driver != "" || lookupErr == nil) {
		return "", errors.New("simulation does not run external package drivers")
	}
	root, err := filepath.Abs(targetDir(target))
	if err != nil {
		return "", err
	}
	for {
		if info, e := os.Lstat(filepath.Join(root, "go.mod")); e == nil && info.Mode().IsRegular() {
			break
		}
		if filepath.Dir(root) == root {
			return "", errors.New("simulate requires a local target in a module")
		}
		root = filepath.Dir(root)
	}
	settings, err := goBuildSettings(root)
	if err != nil {
		return "", err
	}
	if work := settings["GOWORK"]; work != "" && work != "off" {
		return "", errors.New("use a self-contained module for simulation, external GOWORK is unsupported")
	}
	for _, flag := range []string{"-overlay", "-toolexec", "-modfile"} {
		if strings.Contains(settings["GOFLAGS"], flag) {
			return "", fmt.Errorf("simulation does not support %s", flag)
		}
	}
	return root, nil
}

// Ask Go to parse the copied manifest without resolving or fetching modules.
// Relative replacements have to exist inside each independent candidate.
func validateSimulationInputs(ctx context.Context, dir string) error {
	cmd := exec.CommandContext(ctx, "go", "mod", "edit", "-json")
	cmd.Dir = dir
	data, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("read copied module: %w", err)
	}
	var module struct {
		Replace []struct {
			New struct{ Path, Version string }
		}
	}
	if err := json.Unmarshal(data, &module); err != nil {
		return err
	}
	for _, replacement := range module.Replace {
		if replacement.New.Version != "" {
			continue
		}
		path := replacement.New.Path
		if !filepath.IsLocal(path) {
			return fmt.Errorf("replacement %q outside simulation root", path)
		}
		info, err := os.Stat(filepath.Join(dir, path, "go.mod"))
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("missing local replacement %q", path)
		}
	}
	return nil
}

func simulationPolicy(p checkPolicy, root, dir string) (checkPolicy, error) {
	p.options.session = nil
	p.config.CacheEnabled = false
	targets := make([]string, len(p.options.paths))
	for i, target := range p.options.paths {
		rel, err := snapshotTarget(root, target)
		if err != nil {
			return p, err
		}
		targets[i] = filepath.Join(dir, rel)
	}
	p.options.paths = targets
	return p, nil
}

func simulateOne(ctx context.Context, base, dir, file string, p checkPolicy, root string, build BuildInfo, before report.Snapshot) (report.Verification, error) {
	var empty report.Verification
	if err := copySimulation(ctx, base, dir); err != nil {
		return empty, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	touched := map[string]bool{}
	if err := applyCandidate(dir, file, touched); err != nil {
		return empty, err
	}
	candidate, err := simulationPolicy(p, root, dir)
	if err != nil {
		return empty, err
	}
	after, err := captureSnapshot(candidate, build)
	if err != nil {
		return empty, err
	}
	after.Review.Targets = before.Review.Targets
	v, err := compareSnapshots(before, after, "")
	for _, name := range slices.Sorted(maps.Keys(touched)) {
		if before.Sources[name] == "" && after.Sources[name] == "" {
			v.Reasons = append(v.Reasons, "patch touches unanalyzed source: "+name)
			if v.Verdict == "PASS" {
				v.Verdict = "REVIEW_REQUIRED"
			}
		}
	}
	return v, err
}

func copySimulation(ctx context.Context, root, dst string) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if path != root && (d.Name() == ".git" || d.Name() == ".cache") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		name := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.Mkdir(name, 0700)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("unsupported symlink or special file %q", rel)
		}
		if d.Name() == "go.work" {
			return fmt.Errorf("use a self-contained module, found workspace %q", rel)
		}
		return copySimulationFile(path, name)
	})
}

func copySimulationFile(path, name string) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}

// A conservative subset of unified diffs. The only permitted destinations
// are regular Go files in the newly created private copy.
func candidateName(header string) (string, error) {
	path := strings.SplitN(header, "\t", 2)[0]
	if path == "/dev/null" {
		return "", nil
	}
	if strings.HasPrefix(path, "a/") || strings.HasPrefix(path, "b/") {
		path = path[2:]
	}
	if !filepath.IsLocal(path) || filepath.ToSlash(filepath.Clean(path)) != path || !strings.HasSuffix(path, ".go") || strings.ContainsAny(path, "\\:\x00") || strings.Contains("/"+strings.ToLower(path)+"/", "/.git/") {
		return "", fmt.Errorf("unsupported patch path %q", path)
	}
	return path, nil
}
