package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
	baselinepkg "github.com/ExtroNovosib/solidify/internal/baseline"
	"github.com/ExtroNovosib/solidify/internal/report"
)

func showTimings(t *analyzer.Timings, started time.Time) {
	if t == nil {
		return
	}
	t.Render = time.Since(started)
	data, _ := json.Marshal(t)
	fmt.Fprintf(os.Stderr, "solidlint: timings_ns=%s\n", data)
}

func reportCheck(policy checkPolicy, result analysisResult, build BuildInfo) error {
	started := time.Now()
	defer showTimings(result.timings, started)
	opts := policy.options
	for _, path := range []string{opts.jsonOut, opts.sarifOut, opts.statsOut, opts.agentOut} {
		if path == "" {
			continue
		}
		err := writeReport(path, func(w io.Writer) error {
			switch path {
			case opts.agentOut:
				return writeAgentReport(w, policy, result, build)
			case opts.jsonOut:
				data, err := report.EncodeJSON(result.issues)
				if err != nil {
					return err
				}
				_, err = w.Write(data)
				return err
			case opts.sarifOut:
				return report.EncodeSARIF(w, result.issues, report.SARIFMetadata{ToolName: "solidlint", ToolVersion: build.Version})
			default:
				enc := json.NewEncoder(w)
				enc.SetIndent("", "  ")
				return enc.Encode(result.stats)
			}
		})
		if err != nil {
			return fmt.Errorf("write report %q: %w", path, err)
		}
	}
	if opts.groupBy != "" {
		sort.SliceStable(result.issues, func(i, j int) bool { return issuePackage(result.issues[i]) < issuePackage(result.issues[j]) })
	}
	return renderIssues(result, opts, policy.config.Profile, build)
}

func checkReportPaths(policy checkPolicy) error {
	opts := policy.options
	if opts.jsonOut == "" && opts.statsOut == "" && opts.sarifOut == "" && opts.agentOut == "" {
		return nil
	}
	seen := map[string]bool{}
	inputs := []string{policy.configFile, opts.baselinePath, opts.writeBaselinePath}
	for index, p := range append(inputs, opts.jsonOut, opts.sarifOut, opts.statsOut, opts.agentOut) {
		if p == "" {
			continue
		}
		path, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		if dir, e := filepath.EvalSymlinks(filepath.Dir(path)); e == nil {
			path = filepath.Join(dir, filepath.Base(path))
		}
		if index >= len(inputs) {
			name := strings.ToLower(filepath.Base(path))
			if seen[path] || strings.HasSuffix(name, ".go") || name == "go.mod" || name == "go.sum" || name == "go.work" || name == "go.work.sum" || name == ".solidlint.yml" || name == ".solidify.yml" {
				return fmt.Errorf("conflicting input or report path %q", p)
			}
			if info, e := os.Lstat(path); e == nil && !info.Mode().IsRegular() {
				return fmt.Errorf("expected a regular file: %s", path)
			}
		}
		seen[path] = true
	}
	return nil
}

// Write beside the destination so a failed encoding leaves the previous report intact.
func writeReport(path string, encode func(io.Writer) error) error {
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("expected a regular file: %s", path)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".solidlint-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	err = encode(f)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func issuePackage(issue analyzer.Issue) string {
	if pkg := issue.PackagePath(); pkg != "" && pkg != "workspace" {
		return pkg
	}
	return filepath.ToSlash(filepath.Dir(issue.PortablePath()))
}

func githubAnnotations(w io.Writer, issues []analyzer.Issue) error {
	data := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
	property := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C")
	cwd, _ := os.Getwd()
	if root := os.Getenv("GITHUB_WORKSPACE"); root != "" {
		cwd = root
	}
	for _, issue := range issues {
		level := string(issue.Severity)
		if issue.Severity == analyzer.SeverityNote {
			level = "notice"
		}
		path := filepath.ToSlash(workingDirectoryPath(issue.Pos.Filename, cwd))
		if _, err := fmt.Fprintf(w, "::%s file=%s,line=%d,col=%d,title=%s::%s\n", level, property.Replace(path), issue.Pos.Line, issue.Pos.Column, property.Replace(issue.ID()), data.Replace(issue.Message)); err != nil {
			return err
		}
	}
	return nil
}

func markdownReport(w io.Writer, issues []analyzer.Issue, group bool) error {
	escape := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\r", " ", "\n", " ", "|", "&#124;", "`", "&#96;", "[", "&#91;", "]", "&#93;")
	var s strings.Builder
	fmt.Fprintf(&s, "## solidlint · %d findings\n", len(issues))
	last := ""
	for _, issue := range issues {
		name := issuePackage(issue)
		if group && name != last {
			fmt.Fprintf(&s, "\n### %s\n", escape.Replace(name))
			last = name
		}
		fmt.Fprintf(&s, "\n- **%s** `%s` at `%s:%d:%d` — %s\n", issue.Severity, issue.ID(), escape.Replace(issue.PortablePath()), issue.Pos.Line, issue.Pos.Column, escape.Replace(issue.Message))
	}
	_, err := io.WriteString(w, s.String())
	return err
}

func detailedDiff(diff baselinepkg.DiffResult, format string) int {
	if format == "json" {
		data, err := report.EncodeJSON(diff.Added)
		if err != nil {
			return baselineCommandError(err)
		}
		if code := encodeCommandJSON(map[string]any{"added": json.RawMessage(data), "stale": diff.Stale, "live": len(diff.Live)}); code != 0 {
			return code
		}
	} else {
		cwd, _ := os.Getwd()
		for _, issue := range diff.Added {
			fmt.Printf("+ %s [%s]\n", formatIssueLine(issue, cwd), issue.Fingerprint())
		}
		for _, entry := range diff.Stale {
			fmt.Printf("- %s %s %s [%s] %s\n", entry.Path, entry.CheckID, entry.Subject, entry.Fingerprint, entry.Reason)
		}
		return renderBaselineDiff(diff, format, len(diff.Added)+len(diff.Stale) != 0)
	}
	if len(diff.Added)+len(diff.Stale) != 0 {
		return 1
	}
	return 0
}
