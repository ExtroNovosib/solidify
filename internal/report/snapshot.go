package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

// Snapshot records a full selection. A filtered review on its own cannot
// establish whether diagnostics disappeared through policy changes.
type Snapshot struct {
	Routines       *[]analyzer.RoutineEvidence `json:"routines,omitempty"`
	SchemaVersion  int                         `json:"schemaVersion"`
	Kind           string                      `json:"kind"`
	Review         AgentReview                 `json:"review"`
	Sources        map[string]string           `json:"sources"`
	Thresholds     map[string]int              `json:"thresholds"`
	BaselineDigest string                      `json:"baselineDigest,omitempty"`
	Hidden         []Disposition               `json:"hidden"`
	Index          analyzer.RelationshipIndex  `json:"index"`
}

// ValidVersion prevents a v1 snapshot from claiming extended evidence and
// distinguishes an empty v2 analysis from omitted evidence.
func (s Snapshot) ValidVersion() bool {
	if s.Routines == nil {
		return s.SchemaVersion == 1
	}
	if s.SchemaVersion != 2 || *s.Routines == nil {
		return false
	}
	for _, r := range *s.Routines {
		if r.Symbol == "" || !digest(r.Body) || r.Complexity < 1 {
			return false
		}
	}
	return true
}

type Disposition struct {
	Fingerprint string `json:"fingerprint"`
	ID          string `json:"id"`
	Subject     string `json:"subject"`
	File        string `json:"file"`
	Severity    string `json:"severity"`
	State       string `json:"state"`
	Reason      string `json:"reason"`
}

func ReadSnapshot(r io.Reader) (Snapshot, error) {
	var s Snapshot
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return Snapshot{}, fmt.Errorf("read full snapshot (use solidlint snapshot): %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Snapshot{}, errors.New("trailing data after snapshot")
	}
	if !s.ValidVersion() || s.Kind != "snapshot" || s.Review.Scope != "full" || s.Sources == nil || s.Thresholds == nil || s.Hidden == nil || s.Index.Groups == nil || s.Index.Risks == nil || s.Index.Symbols == nil {
		return Snapshot{}, errors.New("expected a full v1 or v2 snapshot, not a filtered review")
	}
	if err := s.Review.validate(); err != nil {
		return Snapshot{}, err
	}
	for path, sum := range s.Sources {
		if path == "" || !digest(sum) {
			return Snapshot{}, errors.New("invalid snapshot source identity")
		}
	}
	for _, h := range s.Hidden {
		if !digest(h.Fingerprint) || h.ID == "" || h.State == "" {
			return Snapshot{}, errors.New("invalid hidden finding")
		}
	}
	if s.BaselineDigest != "" && !digest(s.BaselineDigest) {
		return Snapshot{}, errors.New("invalid baseline digest")
	}
	return s, nil
}

type Change struct {
	State       string `json:"state"`
	Fingerprint string `json:"fingerprint"`
	ID          string `json:"id"`
	File        string `json:"file"`
	Line        int    `json:"line"`
	Severity    string `json:"severity"`
	Reason      string `json:"reason,omitempty"`
}

type Verification struct {
	SchemaVersion       int                     `json:"schemaVersion"`
	Verdict             string                  `json:"verdict"`
	Reasons             []string                `json:"reasons"`
	Behavior            string                  `json:"behavior"`
	Changes             []Change                `json:"changes"`
	Unchanged           int                     `json:"unchanged"`
	Risks               []analyzer.RiskPath     `json:"risks"`
	Remaining           []analyzer.FindingGroup `json:"remaining"`
	Limitations         []string                `json:"limitations"`
	Coverage            analyzer.ExecutionStats `json:"coverage"`
	AddedAPI            []string                `json:"addedAPI"`
	RemovedAPI          []string                `json:"removedAPI"`
	AddedDependencies   []string                `json:"addedDependencies"`
	RemovedDependencies []string                `json:"removedDependencies"`
}
