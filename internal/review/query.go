package review

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

type QueryOptions struct {
	Kind, Name, Package, File, Operation          string
	Line                                          int
	ChangedFiles                                  []string
	IncludeTests, IncludeGenerated, IncludeVendor bool
}

type query struct {
	opts               QueryOptions
	policy             analyzer.ArchitecturePolicy
	index              analyzer.RelationshipIndex
	symbols            map[string]analyzer.QuerySymbol
	names              []string
	incoming, outgoing map[string][]analyzer.QueryEdge
	rows               []Record
	incomplete         bool
}

func (q *query) add(section, ref string, value any) {
	q.rows = append(q.rows, Record{Section: section, Ref: ref, Value: value})
}

// Query resolves the selector in the same post-policy workspace that produced
// the review. File selectors refer to physical lines in the selected build.
func Query(index analyzer.RelationshipIndex, policy analyzer.ArchitecturePolicy, opts QueryOptions) ([]Record, error) {
	q := query{opts: opts, policy: policy, index: index, symbols: map[string]analyzer.QuerySymbol{}, incoming: map[string][]analyzer.QueryEdge{}, outgoing: map[string][]analyzer.QueryEdge{}, incomplete: index.Queries.Incomplete}
	for id, s := range index.Queries.Symbols {
		if (!opts.IncludeTests && opts.Kind != "affected-tests" && strings.HasSuffix(s.Location.Path, "_test.go")) || (!opts.IncludeVendor && s.Vendor) || (!opts.IncludeGenerated && s.Generated) {
			continue
		}
		q.symbols[id] = s
	}
	q.names = slices.Sorted(maps.Keys(q.symbols))
	if opts.Kind == "rules" && opts.Name == "" && opts.File == "" {
		return q.rules(opts.Package)
	}
	targets, err := q.targets()
	if err != nil {
		return nil, err
	}
	if opts.Kind == "rules" {
		return q.rules(q.symbols[targets[0]].Package)
	}
	q.link()
	switch opts.Kind {
	case "affected-tests", "blast-radius":
		q.impact(targets)
	case "similar":
		q.similar(targets[0])
	case "plan-change", "edit-context":
		if err := q.context(targets[0]); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unknown semantic query %q", opts.Kind)
	}
	return q.rows, nil
}

func (q *query) link() {
	for _, e := range q.index.Queries.Edges {
		if _, ok := q.symbols[e.From]; !ok {
			continue
		}
		if _, ok := q.symbols[e.To]; !ok {
			continue
		}
		q.incoming[e.To] = append(q.incoming[e.To], e)
		q.outgoing[e.From] = append(q.outgoing[e.From], e)
	}
	for _, edges := range []map[string][]analyzer.QueryEdge{q.incoming, q.outgoing} {
		for id, values := range edges {
			slices.SortFunc(values, func(a, b analyzer.QueryEdge) int {
				return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To), cmp.Compare(a.Site.Path, b.Site.Path), cmp.Compare(a.Site.Line, b.Site.Line), cmp.Compare(a.Site.Column, b.Site.Column), cmp.Compare(a.Kind, b.Kind))
			})
			edges[id] = slices.Compact(values)
		}
	}
}

func (q *query) targets() ([]string, error) {
	o := q.opts
	if o.Kind == "affected-tests" && (o.ChangedFiles != nil || o.File != "" && o.Line == 0) {
		files := o.ChangedFiles
		if o.File != "" {
			files = []string{o.File}
		}
		var targets []string
		for _, file := range files {
			ids := q.fileMatches(file, 0)
			if len(ids) == 0 {
				q.add("unavailable", file, "No indexed declaration. The file may be deleted, excluded, outside the build or outside the selected packages.")
				q.incomplete = true
			}
			targets = append(targets, ids...)
		}
		slices.Sort(targets)
		return slices.Compact(targets), nil
	}
	var matches []string
	if o.Name != "" {
		if _, ok := q.symbols[o.Name]; ok {
			return []string{o.Name}, nil
		}
		for _, id := range q.names {
			s := q.symbols[id]
			if s.Name == o.Name || strings.HasSuffix(s.Qualified, "/"+o.Name) || strings.HasSuffix(s.Qualified, "."+o.Name) {
				matches = append(matches, id)
			}
		}
	} else if o.File != "" && o.Line > 0 {
		matches = q.fileMatches(o.File, o.Line)
	}
	selector := o.Name
	if selector == "" {
		selector = fmt.Sprintf("%s:%d", o.File, o.Line)
	}
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("no matching declaration for %q in analyzed files", selector)
	case 1:
		return matches, nil
	default:
		return nil, fmt.Errorf("ambiguous %q, candidates include %s", selector, strings.Join(matches, ", "))
	}
}

func (q *query) fileMatches(file string, line int) []string {
	file = path.Clean(file)
	var matches []string
	best, exact := int(^uint(0)>>1), false
	for _, id := range q.names {
		s := q.symbols[id]
		loc := s.Location
		if line > 0 && (loc.Line > line || s.EndLine < line) {
			continue
		}
		if s.SourceKey == file || loc.Path == file {
			if !exact {
				matches = nil
				best = int(^uint(0) >> 1)
				exact = true
			}
		} else if q.opts.ChangedFiles != nil || exact || !strings.HasSuffix(loc.Path, "/"+file) {
			continue
		}
		if line > 0 {
			width := s.EndLine - loc.Line
			if width > best {
				continue
			}
			if width < best {
				matches = nil
				best = width
			}
		}
		matches = append(matches, id)
	}
	return matches
}

type symbolBrief struct {
	Kind      string                    `json:"kind"`
	Location  analyzer.RelationshipSite `json:"location"`
	EndLine   int                       `json:"end_line"`
	Signature string                    `json:"signature,omitempty"`
	Typed     bool                      `json:"typed"`
}

func brief(s analyzer.QuerySymbol) symbolBrief {
	return symbolBrief{Kind: s.Kind, Location: s.Location, EndLine: s.EndLine, Signature: s.Signature, Typed: s.Typed}
}
