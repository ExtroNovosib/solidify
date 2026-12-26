package analyzer

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
)

func layerForbidsImport(layers map[string]ArchitectureLayer, name, imported string) bool {
	layer := layers[name]
	if matchesAnyPackagePattern(imported, layer.ForbiddenImports) {
		return true
	}
	for _, target := range layer.ForbiddenLayers {
		if matchesAnyPackagePattern(imported, layers[target].Packages) {
			return true
		}
	}
	return false
}

// Only the exact package can establish ownership. A same-named interface in
// another package is not evidence that the configured interface moved there.
func inspectContract(pkgs []*packageFiles, contract ArchitectureContract) (ContractStatus, []Issue) {
	owner, reason := contractOwner(pkgs, contract)
	status := ContractStatus{ArchitectureContract: contract, Status: "unverified", Reason: reason}
	if owner == nil {
		return status, nil
	}
	issues := contractIssues(owner, contract)
	if len(issues) > 0 {
		status.Status, status.Reason = "violation", issues[0].Message
	} else {
		status.Status, status.Reason = "verified", "owner and method set satisfy the contract"
	}
	return status, issues
}

func contractOwner(pkgs []*packageFiles, contract ArchitectureContract) (*packageFiles, string) {
	for _, pkg := range pkgs {
		if pkg.pkgPath != contract.Owner {
			continue
		}
		if !pkg.typeComplete || pkg.typePkg == nil || pkg.filteredTypeErr != "" {
			return nil, "owner lacks complete type information"
		}
		if len(pkg.files) == 0 || declaresContract(pkg.removedFiles, contract.Interface) {
			return nil, "owner declaration excluded or generated"
		}
		return pkg, ""
	}
	return nil, "owner outside the loaded scope"
}

func declaresContract(files []*ast.File, name string) bool {
	for _, file := range files {
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.TYPE {
				continue
			}
			for _, spec := range gen.Specs {
				if t, ok := spec.(*ast.TypeSpec); ok && t.Name.Name == name {
					return true
				}
			}
		}
	}
	return false
}

func contractIssues(pkg *packageFiles, contract ArchitectureContract) []Issue {
	qualified := contract.Owner + "." + contract.Interface
	finding := func(pos token.Pos, kind, message string) Issue {
		return issueSpan(pkg.fset, pos, pos+token.Pos(len(contract.Interface)), Issue{
			Rule: RuleDIP, Check: CheckDIPInterfaceContract, Severity: SeverityWarning,
			Message: message, Evidence: "interface-contract:interface=" + qualified + ";kind=" + kind,
		})
	}
	obj, ok := pkg.typePkg.Scope().Lookup(contract.Interface).(*types.TypeName)
	if !ok {
		name := pkg.files[0].Name
		return []Issue{issueAt(pkg.fset, name, Issue{Rule: RuleDIP, Check: CheckDIPInterfaceContract, Severity: SeverityWarning,
			Message: fmt.Sprintf("contract %s is missing from its configured owner", qualified), Evidence: "interface-contract:interface=" + qualified + ";kind=missing-owner"})}
	}
	iface, ok := obj.Type().Underlying().(*types.Interface)
	if !ok {
		return []Issue{finding(obj.Pos(), "not-interface", qualified+" must be an interface")}
	}
	var issues []Issue
	if named, ok := types.Unalias(obj.Type()).(*types.Named); ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() != contract.Owner {
		actual := named.Obj().Pkg().Path()
		issues = append(issues, finding(obj.Pos(), "moved-owner;to="+actual, fmt.Sprintf("contract %s aliases an interface owned by %s", qualified, actual)))
	}
	for _, method := range interfaceMethods(iface) {
		if slices.Contains(contract.AllowedMethods, method) {
			continue
		}
		issues = append(issues, finding(obj.Pos(), "unauthorized-method;methods="+method, fmt.Sprintf("contract %s does not allow method %s", qualified, method)))
	}
	return issues
}
