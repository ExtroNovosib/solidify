package analyzer

import (
	"fmt"
	"go/token"
	"maps"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func validateArchitecture(layers map[string]ArchitectureLayer, contracts []ArchitectureContract) error {
	owners := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(layers)) {
		layer := layers[name]
		if strings.TrimSpace(name) == "" || name != strings.TrimSpace(name) || len(layer.Packages) == 0 {
			return fmt.Errorf("architecture.layers requires a non-empty name and packages for %q", name)
		}
		if err := validateLayer(name, layer, layers); err != nil {
			return err
		}
		for _, pattern := range layer.Packages {
			for _, prev := range slices.Sorted(maps.Keys(owners)) {
				if owners[prev] != name && packagePatternsOverlap(pattern, prev) {
					return fmt.Errorf("architecture.layers: overlapping package owners %q (%s) and %q (%s)", owners[prev], prev, name, pattern)
				}
			}
			owners[pattern] = name
		}
	}
	seen := map[[2]string]bool{}
	for _, contract := range contracts {
		if !validContractOwner(contract.Owner) || !validContractIdentifier(contract.Interface) || len(contract.AllowedMethods) == 0 {
			return fmt.Errorf("architecture.contracts requires an exact owner import path, interface name and non-empty allowed_methods for %q.%s", contract.Owner, contract.Interface)
		}
		key := [2]string{contract.Owner, contract.Interface}
		if seen[key] {
			return fmt.Errorf("architecture.contracts: duplicate declaration for %s.%s", contract.Owner, contract.Interface)
		}
		seen[key] = true
		if err := validateArchitectureEntries("architecture.contracts.allowed_methods", contract.AllowedMethods, validContractIdentifier); err != nil {
			return err
		}
	}
	return nil
}

const importPathRunes = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~+"

func validContractOwner(owner string) bool {
	if !validImportPattern(owner) || strings.HasSuffix(owner, "/") {
		return false
	}
	for _, r := range owner {
		if r != '/' && !strings.ContainsRune(importPathRunes, r) {
			return false
		}
	}
	return true
}

func validContractIdentifier(value string) bool { return value != "_" && token.IsIdentifier(value) }

func validateLayer(name string, layer ArchitectureLayer, layers map[string]ArchitectureLayer) error {
	prefix := "architecture.layers." + name + "."
	if err := validateArchitectureEntries(prefix+"packages", layer.Packages, validImportPattern); err != nil {
		return err
	}
	if err := validateArchitectureEntries(prefix+"forbidden_imports", layer.ForbiddenImports, validImportPattern); err != nil {
		return err
	}
	if err := validateArchitectureEntries(prefix+"forbidden_layers", layer.ForbiddenLayers, func(value string) bool { return strings.TrimSpace(value) != "" }); err != nil {
		return err
	}
	for _, target := range layer.ForbiddenLayers {
		if _, ok := layers[target]; !ok {
			return fmt.Errorf("%sforbidden_layers: unknown layer %q", prefix, target)
		}
	}
	if slices.Contains(layer.ForbiddenLayers, name) {
		return fmt.Errorf("%sforbidden_layers cannot forbid itself", prefix)
	}
	for _, forbidden := range layer.ForbiddenImports {
		for _, pattern := range layer.Packages {
			if packagePatternsOverlap(forbidden, pattern) {
				return fmt.Errorf("%sforbidden_imports conflicts with its own packages: %q", prefix, forbidden)
			}
		}
	}
	return nil
}

func validateArchitectureEntries(key string, entries []string, valid func(string) bool) error {
	seen := map[string]bool{}
	for _, value := range entries {
		if !valid(value) {
			return fmt.Errorf("%s: invalid entry %q", key, value)
		}
		if seen[value] {
			return fmt.Errorf("%s: duplicate entry %q", key, value)
		}
		seen[value] = true
	}
	return nil
}

func canonicalPattern(pattern string) string {
	return strings.TrimSuffix(strings.ReplaceAll(pattern, "\\", "/"), "/")
}

func validImportPattern(pattern string) bool {
	pattern = canonicalPattern(pattern)
	if pattern == "" || strings.HasPrefix(pattern, "/") || path.Clean(pattern) != pattern || pattern == "." || pattern == ".." || strings.HasPrefix(pattern, "../") || strings.IndexFunc(pattern, unicode.IsSpace) >= 0 {
		return false
	}
	for segment := range strings.SplitSeq(pattern, "/") {
		if _, err := path.Match(segment, ""); err != nil {
			return false
		}
	}
	return true
}

// A terminal /** includes its base package. Other wildcards stay within
// one path component, as in matchPackagePattern.
func packagePatternsOverlap(a, b string) bool {
	a, b = canonicalPattern(a), canonicalPattern(b)
	left, right := strings.Split(strings.TrimSuffix(a, "/**"), "/"), strings.Split(strings.TrimSuffix(b, "/**"), "/")
	if len(left) < len(right) && !strings.HasSuffix(a, "/**") || len(right) < len(left) && !strings.HasSuffix(b, "/**") {
		return false
	}
	for i := range min(len(left), len(right)) {
		if !segmentsOverlap(left[i], right[i]) {
			return false
		}
	}
	return true
}

// Walk the product of the two globs. A star may skip or consume one
// character from the other glob. Memoize suffix pairs to bound backtracking.
func segmentsOverlap(a, b string) bool {
	type state struct{ a, b string }
	seen := map[state]bool{}
	pending := []state{{a, b}}
	for len(pending) > 0 {
		cur := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[cur] {
			continue
		}
		seen[cur] = true
		x, y := cur.a, cur.b
		if x == "" && y == "" {
			return true
		}
		if strings.HasPrefix(x, "*") {
			pending = append(pending, state{x[1:], y})
		}
		if strings.HasPrefix(y, "*") {
			pending = append(pending, state{x, y[1:]})
		}
		if x == "" || y == "" {
			continue
		}
		tx, ty := globToken(x), globToken(y)
		switch {
		case tx == "*":
			pending = append(pending, state{x, y[len(ty):]})
		case ty == "*":
			pending = append(pending, state{x[len(tx):], y})
		case globTokensOverlap(tx, ty):
			pending = append(pending, state{x[len(tx):], y[len(ty):]})
		}
	}
	return false
}

func globToken(s string) string {
	if s[0] == '[' {
		return s[:strings.IndexByte(s, ']')+1]
	}
	_, n := utf8.DecodeRuneInString(s)
	return s[:n]
}

func globTokensOverlap(a, b string) bool {
	if a == b || a == "?" || b == "?" {
		return true
	}
	if a[0] != '[' {
		ok, _ := path.Match(b, a)
		return ok
	}
	if b[0] != '[' {
		ok, _ := path.Match(a, b)
		return ok
	}
	// Character classes can intersect only on a valid import-path rune.
	for _, r := range importPathRunes {
		left, _ := path.Match(a, string(r))
		right, _ := path.Match(b, string(r))
		if left && right {
			return true
		}
	}
	return false
}
