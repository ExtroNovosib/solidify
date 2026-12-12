package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	baselinepkg "github.com/ExtroNovosib/solidify/internal/baseline"
)

const guidedBaseline = ".solidlint-baseline.json"

type setupPrompt struct {
	input  *bufio.Scanner
	output io.Writer
}

func (p setupPrompt) ask(question string) (string, error) {
	_, _ = fmt.Fprint(p.output, question, " ")
	if p.input.Scan() {
		return strings.TrimSpace(p.input.Text()), nil
	}
	if err := p.input.Err(); err != nil {
		return "", err
	}
	return "", errors.New("input closed, no files written")
}

func guidedInit(dir, target string, build BuildInfo, input io.Reader, output io.Writer) error {
	p := setupPrompt{bufio.NewScanner(input), output}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	mod, err := os.ReadFile(filepath.Join(abs, "go.mod"))
	if err != nil {
		return fmt.Errorf("guided setup requires a Go module root: %w", err)
	}
	opts, err := parseCheckOptions([]string{"-cache=false", "-quiet", "--", filepath.Join(abs, "...")})
	if err != nil {
		return err
	}
	policy, err := resolveCheckPolicy(opts, build)
	if err != nil {
		return err
	}
	result, err := executeAnalysis(policy)
	if err != nil {
		return err
	}
	if len(result.stats.Packages) == 0 {
		return errors.New("no Go packages to review")
	}
	module := regexp.MustCompile(`(?m)^\s*module\s+([^\s]+)`).FindSubmatch(mod)
	if len(module) > 1 {
		_, _ = fmt.Fprintln(output, "Go module", string(module[1]))
	}
	_, _ = fmt.Fprintf(output, "Profile %s, %d packages, %d existing findings\n", policy.plan.Profile(), len(result.stats.Packages), len(result.issues))
	for _, warning := range result.warnings {
		_, _ = fmt.Fprintln(output, "Warning:", warning)
	}
	for _, issue := range result.issues {
		_, _ = fmt.Fprintln(output, issue.String())
	}
	return p.confirmSetup(abs, target, build.Version, policy.configFile, result)
}

func (p setupPrompt) confirmSetup(abs, target, version, configFile string, result analysisResult) error {
	output := p.output
	var files []setupFile
	if configFile == "" {
		files = append(files, setupFile{".solidlint.yml", ""})
	} else {
		_, _ = fmt.Fprintln(output, "Keep", configFile)
	}
	selected, err := p.chooseIntegrations(abs, target)
	if err != nil {
		return err
	}
	files = append(files, selected...)
	baseline, create, err := p.reviewDebt(abs, result)
	if err != nil {
		return err
	}
	if create {
		files = append(files, setupFile{guidedBaseline, "baseline"})
	}
	if len(files) == 0 {
		_, _ = fmt.Fprintln(output, "No changes needed.")
		return nil
	}
	if preflightErr := checkDestinations(abs, files, false); preflightErr != nil {
		return preflightErr
	}
	for _, file := range files {
		_, _ = fmt.Fprintln(output, "Create", file.path)
	}
	if baseline != nil {
		_, _ = fmt.Fprintln(output, "Enforce new findings relative to", guidedBaseline)
	} else {
		_, _ = fmt.Fprintln(output, "No findings will be accepted.")
	}
	answer, err := p.ask("Write these files? [y/N]")
	if err != nil {
		return err
	}
	if !strings.EqualFold(answer, "yes") && !strings.EqualFold(answer, "y") {
		_, _ = fmt.Fprintln(output, "Cancelled. No files written.")
		return nil
	}
	return installTemplates(abs, files, false, version, baseline)
}

func (p setupPrompt) chooseIntegrations(dir, target string) ([]setupFile, error) {
	if target == "config" {
		answer, err := p.ask("Choose github, gitlab, pre-commit, make or none (comma separated) [github,pre-commit]")
		if err != nil {
			return nil, err
		}
		target = "github,pre-commit"
		if answer != "" {
			target = answer
		}
	}
	var files []setupFile
	seen := map[string]bool{}
	for _, name := range strings.Split(target, ",") {
		name = strings.TrimSpace(name)
		if seen[name] || name == "none" {
			continue
		}
		seen[name] = true
		choice, ok := integrations[name]
		if !ok || name == "golangci" || name == "config" {
			return nil, fmt.Errorf("guided setup requires standalone integrations, got %q", name)
		}
		for _, file := range choice.files {
			if _, err := os.Lstat(filepath.Join(dir, file.path)); err == nil {
				_, _ = fmt.Fprintln(p.output, "Keep existing integration unchanged", file.path)
				continue
			} else if !os.IsNotExist(err) {
				return nil, err
			}
			files = append(files, file)
		}
	}
	return files, nil
}

func (p setupPrompt) reviewDebt(dir string, result analysisResult) ([]byte, bool, error) {
	path := filepath.Join(dir, guidedBaseline)
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return nil, false, fmt.Errorf("expected a regular baseline at %s", path)
		}
		if _, loadErr := baselinepkg.Load(path); loadErr != nil {
			return nil, false, loadErr
		}
		_, _ = fmt.Fprintln(p.output, "Keep existing baseline unchanged", path)
		return []byte{}, false, nil
	} else if !os.IsNotExist(err) {
		return nil, false, err
	}
	if len(result.issues) == 0 || len(result.warnings) > 0 {
		return nil, false, nil
	}
	answer, err := p.ask("Type accept to baseline all reviewed findings, or press Enter to keep them visible.")
	if err != nil || answer != "accept" {
		return nil, false, err
	}
	reason, err := p.ask("Enter a review reason (at least 12 characters).")
	if err != nil {
		return nil, false, err
	}
	doc, _, err := baselinepkg.Update(baselinepkg.Document{}, result.issues, baselinepkg.Annotation{Reason: reason}, false)
	if err != nil {
		return nil, false, err
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	return append(data, '\n'), true, err
}

// Release builds generate workflows pinned to that same version. Local and
// pseudo-version builds must not point consumers at a tag that doesn't exist.
var releaseTag = regexp.MustCompile(`^v([1-9][0-9]*\.[0-9]+|0\.([7-9]|[1-9][0-9]+))\.[0-9]+$`)

func integrationTemplate(name, version string, baseline bool) ([]byte, error) {
	release := releaseTag.MatchString(version)
	if name == "github.yml" && release {
		name = "github-action.yml"
	}
	data, err := templates.ReadFile("templates/" + name)
	if err != nil {
		return nil, err
	}
	if release {
		data = bytes.ReplaceAll(data, []byte("v0.6.0"), []byte(version))
	}
	if baseline {
		switch name {
		case "github-action.yml":
			data = append(data, []byte("          baseline: "+guidedBaseline+"\n")...)
		case "github.yml":
			// A reviewed, expiring baseline already enforces new debt. Never
			// shadow it with the compatibility workflow's temporary baseline.
			data = bytes.Replace(data, []byte("args=()"), []byte("args=(-baseline="+guidedBaseline+")"), 1)
		default:
			data = bytes.ReplaceAll(data, []byte(" check "), []byte(" check -baseline="+guidedBaseline+" "))
		}
	}
	return data, nil
}
