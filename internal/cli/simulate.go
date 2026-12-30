package cli

import (
	"context"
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

	"github.com/ExtroNovosib/solidify/internal/analyzer"
	"github.com/ExtroNovosib/solidify/internal/report"
)

// Keep process-wide Go settings unchanged. Pin the toolchain that loaded
// the original and disable external drivers and module downloads in copies.
type simulationInput struct {
	settings  map[string]string
	work      string
	workspace analyzer.ReviewWorkspace
}

func (s *simulationInput) environment() []string {
	if s == nil {
		return nil
	}
	return append(os.Environ(), "GOWORK="+s.work, "GOTOOLCHAIN="+s.settings["GOVERSION"], "GOPROXY=off", "GONOPROXY=none", "GOVCS=*:off", "GOPACKAGESDRIVER=off")
}

type simulation struct {
	Files     int                  `json:"files,omitempty"`
	Candidate string               `json:"candidate"`
	Error     string               `json:"error,omitempty"`
	Result    *report.Verification `json:"result,omitempty"`
}

func runSimulation(p checkPolicy, build BuildInfo, before report.Snapshot) int {
	if p.options.ranked && p.options.focus != "" {
		i, err := before.Review.Lookup(p.options.focus)
		if err != nil {
			return configUsageError(err.Error())
		}
		p.options.focus = before.Review.Findings[i].Fingerprint
	}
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
	if p.options.ranked {
		ranking := rankSimulations(outcomes, p.options.focus)
		if p.options.format == "json" {
			if encodeCommandJSON(map[string]any{"schemaVersion": 2, "candidates": outcomes, "ranking": ranking}) != 0 {
				return 2
			}
		} else {
			for _, c := range ranking.Candidates {
				fmt.Printf("%d. %q %s\n", c.Rank, c.Candidate, strings.Join(c.Reasons, ", "))
			}
			if ranking.Winner != "" {
				fmt.Printf("Recommended %q\n", ranking.Winner)
			}
			fmt.Println(strings.Join(ranking.Reasons, ", "))
		}
	} else if p.options.format == "json" {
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
	settings, err := goBuildSettings(root)
	if err != nil {
		return nil, err
	}
	layout, err := discoverSimulation(ctx, root, settings["GOWORK"])
	if err != nil {
		return nil, err
	}
	p.options.ctx = ctx
	p.options.simulation = &simulationInput{settings: settings, work: "off"}
	// Copy once, including local edits. No Git operations or project scripts.
	temp, err := os.MkdirTemp("", "solidlint-simulate-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(temp) }()
	base := filepath.Join(temp, "original")
	if err = layout.copy(ctx, base); err != nil {
		return nil, err
	}
	verify := filepath.Join(temp, "validation")
	if err = copySimulation(ctx, base, verify); err != nil {
		return nil, err
	}
	copied, err := layout.capture(ctx, p, verify, build)
	if err != nil {
		return nil, fmt.Errorf("cannot reproduce starting inputs in isolation: %w", err)
	}
	if err = matchStartingPoint(before, copied); err != nil {
		return nil, err
	}
	return layout.simulateAlternatives(ctx, base, temp, p, build, before)
}

func (l simulationLayout) simulateAlternatives(ctx context.Context, base, temp string, p checkPolicy, build BuildInfo, before report.Snapshot) ([]simulation, error) {
	var outcomes []simulation
	for n, file := range p.options.candidates {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dir := filepath.Join(temp, fmt.Sprintf("candidate-%d", n))
		outcome := simulation{Candidate: file}
		touched := map[string]bool{}
		v, e := l.simulateOne(ctx, base, dir, file, p, build, before, touched)
		if p.options.ranked {
			outcome.Files = len(touched)
		}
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
		if _, e := os.Stat(filepath.Join(root, "go.work")); e == nil && os.Getenv("GOWORK") != "off" {
			break
		}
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
	for _, flag := range []string{"-overlay", "-toolexec", "-modfile"} {
		if strings.Contains(settings["GOFLAGS"], flag) {
			return "", fmt.Errorf("simulation does not support %s", flag)
		}
	}
	return root, nil
}

func (l simulationLayout) capture(ctx context.Context, p checkPolicy, dir string, build BuildInfo) (report.Snapshot, error) {
	var empty report.Snapshot
	deps := map[string]string{}
	if err := l.bind(dir, deps); err != nil {
		return empty, err
	}
	sums, err := l.prepare(ctx, dir)
	if err != nil {
		return empty, err
	}
	clone, err := simulationPolicy(p, l.anchor, dir)
	if err != nil {
		return empty, err
	}

	if l.work != "" {
		clone.options.simulation.work = l.mapped(dir, l.work)
	}
	s, err := captureSnapshot(clone, build)
	if err != nil {
		return empty, err
	}
	maps.Copy(s.Sources, deps)
	for key, sum := range s.Sources {
		if original := sums[sum]; original != "" && isModuleManifest(key) {
			s.Sources[key] = original
		}
	}
	return s, nil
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

func (l simulationLayout) simulateOne(ctx context.Context, base, dir, file string, p checkPolicy, build BuildInfo, before report.Snapshot, touched map[string]bool) (report.Verification, error) {
	var empty report.Verification
	if err := copySimulation(ctx, base, dir); err != nil {
		return empty, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := applyCandidate(l.mapped(dir, l.root), file, touched); err != nil {
		return empty, err
	}

	after, err := l.capture(ctx, p, dir, build)
	if err != nil {
		return empty, err
	}
	after.Review.Targets = before.Review.Targets
	v, err := compareSnapshots(before, after, p.options.focus)
	for _, name := range slices.Sorted(maps.Keys(touched)) {
		key := p.options.simulation.workspace.SourceKey(filepath.Join(l.mapped(dir, l.root), name))
		if isModuleManifest(name) {
			v.Reasons = append(v.Reasons, "module inputs changed: "+name)
			if v.Verdict == "PASS" {
				v.Verdict = "REVIEW_REQUIRED"
			}
		} else if before.Sources[key] == "" && after.Sources[key] == "" {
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

func isModuleManifest(path string) bool {
	return filepath.Base(path) == "go.mod" || filepath.Base(path) == "go.sum"
}

// A conservative subset of unified diffs in a newly created private copy.
func candidateName(header string) (string, error) {
	path := strings.SplitN(header, "\t", 2)[0]
	if path == "/dev/null" {
		return "", nil
	}
	if strings.HasPrefix(path, "a/") || strings.HasPrefix(path, "b/") {
		path = path[2:]
	}
	if !filepath.IsLocal(path) || filepath.ToSlash(filepath.Clean(path)) != path || (!strings.HasSuffix(path, ".go") && !isModuleManifest(path)) || strings.ContainsAny(path, "\\:\x00") || strings.Contains("/"+strings.ToLower(path)+"/", "/.git/") {
		return "", fmt.Errorf("unsupported patch path %q", path)
	}
	return path, nil
}
