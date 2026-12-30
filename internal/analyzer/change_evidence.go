package analyzer

import (
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/format"
	"go/token"
	"slices"
	"strings"
)

// RoutineEvidence complements SymbolContext for opt-in comparisons. Store a
// digest of the formatted body, never its source or literal values.
type RoutineEvidence struct {
	Symbol     string `json:"symbol"`
	Body       string `json:"body"`
	Complexity int    `json:"complexity"`
}

// ReviewRoutines uses the exact post-selection ASTs already loaded for review.
// A body digest can support similarity, but cannot establish equivalent behavior.
func ReviewRoutines(pkgs []*packageFiles) ([]RoutineEvidence, error) {
	out := []RoutineEvidence{}
	for _, p := range pkgs {
		for _, file := range p.files {
			if skipGenerated(p, file) {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil || fn.Name.Name == "init" || fn.Name.Name == "_" {
					continue
				}
				name := p.pkgPath + "."
				if fn.Recv != nil && len(fn.Recv.List) > 0 {
					name += receiverTypeName(fn.Recv.List[0].Type) + "."
				}
				h := sha256.New()
				if err := format.Node(h, token.NewFileSet(), fn.Body); err != nil {
					return nil, fmt.Errorf("summarize %s: %w", name+fn.Name.Name, err)
				}
				out = append(out, RoutineEvidence{Symbol: name + fn.Name.Name, Body: fmt.Sprintf("%x", h.Sum(nil)), Complexity: functionComplexity(fn)})
			}
		}
	}
	slices.SortFunc(out, func(a, b RoutineEvidence) int { return strings.Compare(a.Symbol, b.Symbol) })
	return out, nil
}
