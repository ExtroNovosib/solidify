package review

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

const (
	maxImpactDepth = 12
	maxImpactEdges = 50000
)

type witness struct {
	Symbol   string                    `json:"symbol"`
	Class    string                    `json:"class"`
	Location analyzer.RelationshipSite `json:"location"`
	Path     []analyzer.QueryEdge      `json:"path"`
	Command  string                    `json:"command,omitempty"`
}

// Walk incoming edges breadth first, tracking speculative and observed
// reachability separately. A short speculative route must not hide a longer
// observed call chain. Each path is printed from its consumer to the change.
func (q *query) walk(roots []string) ([]witness, bool) {
	type key struct {
		id        string
		potential bool
	}
	queue := make([]key, 0, len(roots))
	paths := map[key][]analyzer.QueryEdge{}
	for _, id := range roots {
		k := key{id: id}
		queue = append(queue, k)
		paths[k] = []analyzer.QueryEdge{}
	}
	count, truncated := 0, false
search:
	for i := 0; i < len(queue); i++ {
		k := queue[i]
		for _, e := range q.incoming[k.id] {
			count++
			if count > maxImpactEdges {
				truncated = true
				break search
			}
			next := key{id: e.From, potential: k.potential || e.Potential}
			if _, ok := paths[next]; ok {
				continue
			}
			if _, ok := paths[key{id: next.id}]; ok {
				continue
			}
			if len(paths[k]) >= maxImpactDepth {
				truncated = true
				continue
			}
			paths[next] = append([]analyzer.QueryEdge{e}, paths[k]...)
			queue = append(queue, next)
		}
	}
	var out []witness
	for _, k := range queue {
		s := q.symbols[k.id]
		if k.potential {
			if _, found := paths[key{id: k.id}]; found {
				continue
			}
		}
		path := paths[k]
		class := "direct"
		if k.potential {
			class = "potential"
		} else if len(path) > 1 {
			class = "transitive"
		}
		if q.opts.Kind == "affected-tests" {
			if s.TestPackage == "" {
				continue
			}
			if class == "transitive" {
				class = "indirect"
			}
		} else if len(path) == 0 {
			continue
		}
		w := witness{Symbol: k.id, Class: class, Location: s.Location, Path: path}
		if s.TestPackage != "" {
			w.Command = testSuggestion(s.TestPackage, s.Name)
		}
		out = append(out, w)
	}
	return out, truncated
}

var safeTestPackage = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]*$`)
var safeTestName = regexp.MustCompile(`^Test[A-Za-z0-9_]*$`)

func testSuggestion(pkg, name string) string {
	if !safeTestPackage.MatchString(pkg) || !safeTestName.MatchString(name) || strings.Contains(pkg, "..") {
		return ""
	}
	return fmt.Sprintf("go test -run '^%s$' %s", name, pkg)
}

func (q *query) impact(targets []string) {
	tests := q.opts.Kind == "affected-tests"
	paths, truncated := q.walk(targets)
	incomplete := q.incomplete || truncated || (tests && !q.index.Queries.TestsLoaded)
	for _, reason := range q.index.Limitations {
		if strings.Contains(reason, "pair limit") || strings.Contains(reason, "Indirect calls") || strings.Contains(reason, "Incomplete types") {
			incomplete = true
		}
	}
	status := "observed"
	switch {
	case len(paths) == 0 && incomplete:
		status = "unknown"
	case len(paths) == 0:
		status = "no_observed"
	case !slices.ContainsFunc(paths, func(w witness) bool { return w.Class != "potential" }):
		status = "potential"
	}
	q.add("summary", q.opts.Kind, map[string]any{"status": status, "partial": incomplete, "truncated": truncated, "targets": len(targets), "matches": len(paths), "scope": "Selected build only. Static reachability does not establish runtime coverage."})
	for _, id := range targets {
		q.add("target", id, brief(q.symbols[id]))
	}
	for _, w := range paths {
		section := w.Class
		if tests {
			section = "tests"
		}
		q.add(section, w.Symbol, w)
	}
}
