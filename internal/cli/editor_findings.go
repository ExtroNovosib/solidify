package cli

import (
	"fmt"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

type editorPosition struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type editorRange struct {
	Start editorPosition `json:"start"`
	End   editorPosition `json:"end"`
}

type editorLocation struct {
	URI   string      `json:"uri"`
	Range editorRange `json:"range"`
}

type editorRelated struct {
	Location editorLocation `json:"location"`
	Message  string         `json:"message"`
}

type editorFinding struct {
	issue    analyzer.Issue
	location editorLocation
	related  []editorRelated
}

func (p editorPosition) before(other editorPosition) bool {
	return p.Line < other.Line || p.Line == other.Line && p.Character < other.Character
}

func (r editorRange) contains(p editorPosition) bool {
	return p == r.Start || r.Start.before(p) && p.before(r.End)
}

// token.Position columns count bytes from 1. Editors use zero-based UTF-16
// code units by default, even with UTF-8 encoded JSON and Go source.
func editorPoint(lines []string, pos token.Position) (editorPosition, bool) {
	if pos.Line <= 0 || pos.Line > len(lines) || pos.Column <= 0 {
		return editorPosition{}, false
	}
	line, col := lines[pos.Line-1], pos.Column-1
	if col > len(line) || col < len(line) && !utf8.RuneStart(line[col]) {
		return editorPosition{}, false
	}
	width := 0
	for _, r := range line[:col] {
		width += utf16.RuneLen(r)
	}
	return editorPosition{Line: pos.Line - 1, Character: width}, true
}

func (w *editorWorkspace) index(issues []analyzer.Issue) {
	root, err := os.OpenRoot(w.dir)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	cache := map[string][]string{}
	locate := func(pos, end token.Position) (editorLocation, bool) {
		path := filepath.Clean(pos.Filename)
		lines, found := cache[path]
		if !found {
			lines = w.source(root, path)
			cache[path] = lines
		}
		start, ok := editorPoint(lines, pos)
		if !ok {
			return editorLocation{}, false
		}
		stop, known := editorPoint(lines, end)
		if !known || !start.before(stop) {
			stop = start
			if r, n := utf8.DecodeRuneInString(lines[start.Line][pos.Column-1:]); n > 0 {
				stop.Character += utf16.RuneLen(r)
			}
		}
		uri := editorURI(path)
		if doc := w.open[path]; doc != nil {
			uri = doc.uri
		}
		return editorLocation{uri, editorRange{start, stop}}, true
	}

	for _, issue := range issues {
		location, ok := locate(issue.Pos, issue.End)
		if !ok {
			continue
		}
		f := editorFinding{issue: issue, location: location}
		for _, other := range issue.Related {
			if target, valid := locate(other.Pos, token.Position{}); valid {
				f.related = append(f.related, editorRelated{target, other.Message})
			}
		}
		path := filepath.Clean(issue.Pos.Filename)
		w.findings[path] = append(w.findings[path], f)
	}
}

func (w *editorWorkspace) source(root *os.Root, path string) []string {
	rel, err := filepath.Rel(w.dir, path)
	if err != nil || !filepath.IsLocal(rel) || filepath.Ext(path) != ".go" {
		return nil
	}
	doc := w.open[path]
	if doc != nil && doc.dirty {
		return nil
	}
	data, err := root.ReadFile(rel)
	if err != nil {
		return nil
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if doc != nil && doc.text != nil && strings.ReplaceAll(*doc.text, "\r\n", "\n") != text {
		return nil
	}
	return strings.Split(text, "\n")
}

func (f editorFinding) diagnostic() editorObject {
	issue := f.issue
	var severity int
	switch issue.Severity {
	case analyzer.SeverityError:
		severity = 1
	case analyzer.SeverityWarning:
		severity = 2
	case analyzer.SeverityNote:
		severity = 3
	}
	d := editorObject{
		"range": f.location.Range, "source": "solidlint", "code": issue.ID(),
		"severity": severity, "message": issue.Message,
		"data": editorObject{"fingerprint": issue.Fingerprint(), "subject": issue.Subject, "evidence": issue.Evidence},
	}
	if len(f.related) != 0 {
		d["relatedInformation"] = f.related
	}
	if check, found := analyzer.CheckMetadata(issue.Check); found && check.HelpURI != "" {
		d["codeDescription"] = editorObject{"href": check.HelpURI}
	}
	return d
}

func (w *editorWorkspace) lookup(method, path string, p editorParams) any {
	doc := w.open[path]
	if doc == nil || doc.dirty {
		return nil
	}
	if method == "textDocument/codeAction" {
		return w.actions(path, p)
	}
	for _, f := range w.findings[path] {
		if !f.location.Range.contains(p.Position) {
			continue
		}
		if method == "textDocument/definition" {
			locations := make([]editorLocation, 0, len(f.related))
			for _, target := range f.related {
				if other := w.open[editorPath(target.Location.URI)]; other == nil || !other.dirty {
					locations = append(locations, target.Location)
				}
			}
			return locations
		}
		i := f.issue
		check, _ := analyzer.CheckMetadata(i.Check)
		advice := describeCheck(check)
		value := fmt.Sprintf("%s · %s\n%s\n\n%s\n%s\n\n%s\n%s", i.ID(), i.Subject, i.Message,
			advice.Description, i.Evidence, advice.Remediation, advice.Exception)
		return editorObject{"contents": editorObject{"kind": "plaintext", "value": value}, "range": f.location.Range}
	}
	return nil
}
