package report

import "github.com/ExtroNovosib/solidify/internal/analyzer"

// Consolidated keeps the original check and comparison decisions independent.
// An omitted comparison was not requested. An unavailable comparison carries
// its own diagnostic and never stands in for a successful scan.
type Consolidated struct {
	SchemaVersion int                `json:"schemaVersion"`
	Verdict       string             `json:"verdict"`
	ExitCode      int                `json:"exitCode"`
	Behavior      string             `json:"behavior"`
	Check         FullCheck          `json:"check"`
	Verify        *Comparison        `json:"verify,omitempty"`
	Impact        *Comparison        `json:"impact,omitempty"`
	Scope         string             `json:"scope,omitempty"`
	Diagnostics   []ChangeDiagnostic `json:"diagnostics"`
	Alternatives  []Alternative      `json:"alternatives"`
	Limitations   []string           `json:"limitations"`
}

type FullCheck struct {
	ExitCode int          `json:"exitCode"`
	Error    string       `json:"error,omitempty"`
	Review   *AgentReview `json:"review,omitempty"`
}

type Comparison struct {
	ExitCode int           `json:"exitCode"`
	Error    string        `json:"error,omitempty"`
	Revision string        `json:"revision,omitempty"`
	Result   *Verification `json:"result,omitempty"`
}

type ChangeDiagnostic struct {
	ID          string                      `json:"id"`
	Comparison  string                      `json:"comparison"`
	Before      string                      `json:"before"`
	After       string                      `json:"after"`
	Locations   []analyzer.RelationshipSite `json:"locations"`
	Confidence  string                      `json:"confidence"`
	Exception   string                      `json:"exception"`
	Uncertainty string                      `json:"uncertainty"`
	Correction  string                      `json:"correction"`
	Enforced    bool                        `json:"enforced"`
}

type Alternative struct {
	Fingerprint   string   `json:"fingerprint"`
	Rank          int      `json:"rank"`
	Action        string   `json:"action"`
	Compatibility string   `json:"compatibility"`
	Scope         string   `json:"scope"`
	Methods       []string `json:"methods"`
	Fields        []string `json:"fields"`
	Dependencies  []string `json:"dependencies"`
	API           string   `json:"api"`
	Tests         []string `json:"tests"`
	Exception     string   `json:"exception"`
	Uncertainty   string   `json:"uncertainty"`
}

type Ranking struct {
	Winner     string            `json:"winner,omitempty"`
	Reasons    []string          `json:"reasons"`
	Candidates []RankedCandidate `json:"candidates"`
}

type RankedCandidate struct {
	Candidate string   `json:"candidate"`
	Rank      int      `json:"rank"`
	Reasons   []string `json:"reasons"`
}
