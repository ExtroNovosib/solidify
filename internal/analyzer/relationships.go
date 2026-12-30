package analyzer

import (
	"fmt"
	"slices"
	"strings"
)

// RelationshipIndex is rebuilt from the selected files, including on issue cache hits.
// It does not participate in diagnostic identity, suppression or cache serialization.
type RelationshipIndex struct {
	Queries     QueryIndex      `json:"-"`
	Groups      []FindingGroup  `json:"groups"`
	Risks       []RiskPath      `json:"risks"`
	Symbols     []SymbolContext `json:"symbols"`
	Limitations []string        `json:"limitations"`
}

type RelationshipSite struct {
	Kind   string `json:"kind"`
	Symbol string `json:"symbol"`
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
}

type FindingGroup struct {
	Key          string             `json:"key"`
	Family       Rule               `json:"family"`
	Summary      string             `json:"summary"`
	Advice       string             `json:"advice"`
	Fingerprints []string           `json:"fingerprints"`
	Symbols      []string           `json:"symbols"`
	Signatures   []string           `json:"signatures"`
	Constraints  []string           `json:"constraints"`
	Exceptions   []string           `json:"exceptions"`
	Uncertainty  []string           `json:"uncertainty"`
	Tests        []string           `json:"tests"`
	Evidence     []RelationshipSite `json:"evidence"`
}

type RiskPath struct {
	Key         string             `json:"key"`
	Kind        string             `json:"kind"`
	Strength    string             `json:"strength"`
	Summary     string             `json:"summary"`
	Fingerprint string             `json:"fingerprint"`
	Evidence    []RelationshipSite `json:"evidence"`
}

type SymbolContext struct {
	Signature       string             `json:"signature,omitempty"`
	Name            string             `json:"name"`
	Qualified       string             `json:"qualified"`
	Kind            string             `json:"kind"`
	Package         string             `json:"package"`
	Location        RelationshipSite   `json:"location"`
	Methods         []string           `json:"methods"`
	Implementations []string           `json:"implementations"`
	Dependencies    []string           `json:"dependencies"`
	Signatures      []string           `json:"signatures"`
	Fingerprints    []string           `json:"fingerprints"`
	Clusters        []SymbolGroup      `json:"clusters"`
	Evidence        []RelationshipSite `json:"evidence"`
}

func emptyRelationships() RelationshipIndex {
	return RelationshipIndex{Groups: []FindingGroup{}, Risks: []RiskPath{}, Symbols: []SymbolContext{}, Limitations: []string{}}
}

// Select limits the result to matching declarations and their related evidence.
// Either the full import path or an unambiguous suffix can qualify a symbol.
func (idx RelationshipIndex) Select(kind, name string) (RelationshipIndex, error) {
	if name == "" && kind == "" {
		return idx, nil
	}
	out := emptyRelationships()
	out.Limitations = idx.Limitations
	var candidates []string
	refs := map[string]bool{}
	for _, s := range idx.Symbols {
		match := kind == "package" && (s.Package == name || strings.HasSuffix(s.Package, "/"+name))
		if kind != "package" && (kind == "" || kind == "symbol" || kind == s.Kind) {
			match = s.Name == name || s.Qualified == name || strings.HasSuffix(s.Qualified, "/"+name) || strings.HasSuffix(s.Qualified, "."+name)
		}
		if !match {
			continue
		}
		out.Symbols = append(out.Symbols, s)
		candidates = append(candidates, s.Qualified)
		for _, f := range s.Fingerprints {
			refs[f] = true
		}
	}
	if len(candidates) == 0 {
		return out, fmt.Errorf("no matching %s declaration for %q in analyzed files", kind, name)
	}
	if kind != "package" && len(candidates) > 1 {
		slices.Sort(candidates)
		return emptyRelationships(), fmt.Errorf("ambiguous %q, candidates include %s", name, strings.Join(candidates, ", "))
	}
	for _, g := range idx.Groups {
		if slices.ContainsFunc(g.Fingerprints, func(f string) bool { return refs[f] }) {
			out.Groups = append(out.Groups, g)
		}
	}
	for _, r := range idx.Risks {
		if refs[r.Fingerprint] {
			out.Risks = append(out.Risks, r)
		}
	}
	return out, nil
}
