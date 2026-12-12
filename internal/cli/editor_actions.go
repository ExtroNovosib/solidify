package cli

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

const editorReasonPrefix = "//solidlint:reason "

// LSP has no standard free-form prompt for a code action. Require a reviewed
// explanation on its own line and change only that marker, leaving the reason
// and surrounding source intact. The client owns the versioned edit.
func (w *editorWorkspace) actions(path string, p editorParams) []editorObject {
	actions := []editorObject{}
	doc := w.open[path]
	if doc.version == nil || doc.text == nil || len(p.Context.Only) != 0 && !slices.Contains(p.Context.Only, "quickfix") {
		return actions
	}
	for _, f := range w.findings[path] {
		r := f.location.Range
		if !r.contains(p.Range.Start) && (!p.Range.Start.before(r.Start) || !r.Start.before(p.Range.End)) {
			continue
		}
		if _, ok := analyzer.CheckMetadata(f.issue.Check); !ok {
			continue
		}
		edit := w.suppression(path, f.issue)
		if edit == nil {
			continue
		}
		change := editorObject{
			"textDocument": editorObject{"uri": doc.uri, "version": *doc.version},
			"edits":        []editorObject{edit},
		}
		actions = append(actions, editorObject{
			"title": "Suppress " + f.issue.ID() + " with the recorded reason", "kind": "quickfix",
			"diagnostics": []editorObject{f.diagnostic()},
			"edit":        editorObject{"documentChanges": []editorObject{change}},
		})
	}
	return actions
}

func (w *editorWorkspace) suppression(path string, issue analyzer.Issue) editorObject {
	line := issue.Pos.Line
	if line < 2 {
		return nil
	}
	root, err := os.OpenRoot(w.dir)
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	lines := w.source(root, path)
	if line > len(lines) {
		return nil
	}
	prev := lines[line-2]
	marker := strings.TrimLeft(prev, " \t")
	if !strings.HasPrefix(marker, editorReasonPrefix) || !editorReason(marker[len(editorReasonPrefix):]) {
		return nil
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, strings.Join(lines, "\n"), parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	// A lookalike inside a raw string or a block comment is not a directive.
	real := false
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if comment.Text == marker && fset.PositionFor(comment.Pos(), false).Line == line-1 {
				real = true
			}
		}
	}
	if !real {
		return nil
	}
	first, last := line-1, line
	for _, decl := range file.Decls {
		start, end := fset.PositionFor(decl.Pos(), false).Line, fset.PositionFor(decl.End(), false).Line
		if start <= line && end >= line-1 {
			first, last = min(first, start), max(last, end)
		}
	}
	if w.sharedScope(path, issue, first, last) {
		return nil
	}
	start := editorPosition{line - 2, len(prev) - len(marker) + len("//solidlint:")}
	end := editorPosition{line - 2, start.Character + len("reason")}
	return editorObject{"range": editorRange{start, end}, "newText": "ignore " + issue.ID()}
}

// Declaration headers and related sites can also consume a line suppression.
// Conservatively withhold the edit if another matching site shares the declaration.
func (w *editorWorkspace) sharedScope(path string, issue analyzer.Issue, first, last int) bool {
	inScope := func(p token.Position) bool {
		return filepath.Clean(p.Filename) == path && p.Line >= first && p.Line <= last
	}
	for _, other := range w.sites {
		if other.Check != issue.Check || other.Identity == issue.Identity && other.Subject == issue.Subject && other.Pos == issue.Pos {
			continue
		}
		if inScope(other.Pos) {
			return true
		}
		for _, related := range other.Related {
			if inScope(related.Pos) {
				return true
			}
		}
	}
	return false
}

func editorReason(reason string) bool {
	if strings.IndexFunc(reason, unicode.IsControl) >= 0 {
		return false
	}
	words := strings.Fields(strings.ToLower(reason))
	if len(words) < 2 {
		return false
	}
	switch strings.Trim(words[0], "<>:.") {
	case "todo", "fixme", "reason", "placeholder", "insert", "explain":
		return false
	}
	return strings.ContainsFunc(reason, unicode.IsLetter)
}
