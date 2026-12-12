package analyzer

import "path/filepath"

// ExtractionCandidates derives advisory method clusters for the expanded UI.
// Keep these out of canonical findings and caches, including on warm runs.
func ExtractionCandidates(pkgs []*packageFiles, cfg Config, issues []Issue) map[string][]SymbolGroup {
	out := map[string][]SymbolGroup{}
	targets := map[string]map[int][]Issue{}
	for _, issue := range issues {
		if issue.Check == CheckSRPLargeType || issue.Check == CheckSRPGodType || issue.Check == CheckSRPLowCohesionType {
			if len(issue.Groups) > 1 {
				out[issue.Fingerprint()] = issue.Groups
				continue
			}
			file := filepath.Clean(issue.Pos.Filename)
			if targets[file] == nil {
				targets[file] = map[int][]Issue{}
			}
			targets[file][issue.Pos.Line] = append(targets[file][issue.Pos.Line], issue)
		}
	}
	if len(targets) == 0 {
		return out
	}
	for _, pkg := range prepareRunPackages(pkgs, cfg) {
		for _, file := range pkg.files {
			if targets[filepath.Clean(pkg.fset.Position(file.Pos()).Filename)] == nil {
				continue
			}
			for _, p := range buildSRPTypeProfiles(pkg.fset, pkg.files, pkg.info, pkg.typePkg, pkg) {
				pos := pkg.fset.Position(p.pos)
				for _, issue := range targets[filepath.Clean(pos.Filename)][pos.Line] {
					if pos.Column == issue.Pos.Column && len(p.metrics.lcom4) > 1 {
						out[issue.Fingerprint()] = srpProfileSymbolGroups(p)
					}
				}
			}
			break
		}
	}
	return out
}
