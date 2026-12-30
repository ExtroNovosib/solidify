// Package review provides transport-independent semantic queries and change analysis.
package review

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Record is one independently addressable piece of evidence.
type Record struct {
	Section string `json:"section"`
	Ref     string `json:"ref"`
	Value   any    `json:"value"`
}

// Delta keeps additions and replacements, then reports removals in original order.
func Delta(before, after []Record) []Record {
	type key struct {
		section, ref string
		value        [32]byte
	}
	identity := func(r Record) key {
		b, _ := json.Marshal(r.Value)
		return key{r.Section, r.Ref, sha256.Sum256(b)}
	}
	old := map[key]int{}
	for _, r := range before {
		old[identity(r)]++
	}
	out := []Record{}
	for _, r := range after {
		k := identity(r)
		if old[k] > 0 {
			old[k]--
			continue
		}
		out = append(out, r)
	}
	for _, r := range before {
		k := identity(r)
		if old[k] > 0 {
			out = append(out, Record{Section: "removed", Ref: r.Ref, Value: r.Section})
			old[k]--
		}
	}
	return out
}

// SelectRecords reports discoverable sections even if the request selects a subset.
func SelectRecords(rows []Record, selection string) ([]Record, []string, error) {
	var sections []string
	for _, r := range rows {
		if !slices.Contains(sections, r.Section) {
			sections = append(sections, r.Section)
		}
	}
	slices.Sort(sections)
	if selection == "" {
		return rows, sections, nil
	}
	wanted := strings.Split(selection, ",")
	for _, s := range wanted {
		if !slices.Contains(sections, s) {
			return nil, nil, fmt.Errorf("unknown or empty section %q, available: %s", s, strings.Join(sections, ","))
		}
	}
	out := []Record{}
	for _, r := range rows {
		if slices.Contains(wanted, r.Section) {
			out = append(out, r)
		}
	}
	return out, sections, nil
}
