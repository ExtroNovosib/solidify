package cli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/report"
)

// Keep evidence dimensions separate. A smaller patch cannot pay for a new
// risk or failure to address the target. Incomparable alternatives tie.
type candidateQuality struct {
	name    string
	status  int // pass, review required, regression, unavailable
	costs   []int
	reasons []string
}

func assessCandidate(s simulation, focus string) candidateQuality {
	q := candidateQuality{name: s.Candidate}
	if s.Error != "" || s.Result == nil {
		q.status, q.reasons = 3, []string{"Unavailable: " + s.Error}
		return q
	}
	v := s.Result
	switch v.Verdict {
	case "PASS":
	case "REGRESSION":
		q.status = 2
	default:
		q.status = 1
	}
	var additions, hidden, unresolved int
	if focus != "" {
		unresolved = 1
	}
	for _, c := range v.Changes {
		switch c.State {
		case "absent":
			if focus != "" && strings.HasPrefix(c.Fingerprint, focus) {
				unresolved = 0
			}
		case "introduced", "expired":
			additions++
		default:
			hidden++
		}
	}
	api := len(v.AddedAPI) + len(v.RemovedAPI)
	deps := len(v.AddedDependencies) + len(v.RemovedDependencies)
	q.costs = []int{additions, hidden, len(v.Risks), len(v.Remaining), unresolved, len(v.RemovedAPI), api, deps, s.Files}
	q.reasons = []string{v.Verdict,
		fmt.Sprintf("%d new or expired findings, %d hidden or possibly moved", additions, hidden),
		fmt.Sprintf("%d new risks, %d remaining groups", len(v.Risks), len(v.Remaining)),
		fmt.Sprintf("%d API removals, %d API additions, %d dependency changes, %d files", len(v.RemovedAPI), len(v.AddedAPI), deps, s.Files),
	}
	if focus != "" {
		if unresolved == 0 {
			q.reasons = append(q.reasons, "Focused finding absent.")
		} else {
			q.reasons = append(q.reasons, "Focused finding unresolved.")
			q.status = max(q.status, 1)
		}
	}
	return q
}

func (q candidateQuality) dominates(other candidateQuality) bool {
	if q.status != other.status {
		return q.status < other.status
	}
	better := false
	for i, cost := range q.costs {
		if cost > other.costs[i] {
			return false
		}
		better = better || cost < other.costs[i]
	}
	return better
}

func rankSimulations(outcomes []simulation, focus string) report.Ranking {
	ranking := report.Ranking{Candidates: []report.RankedCandidate{}, Reasons: []string{
		"Validity and verdict come first. Within a verdict, compare target resolution, new and hidden findings, risks, contracts, dependencies and patch scope.",
		"Static evidence only. Behavior and external callers remain unverified.",
	}}
	qualities := make([]candidateQuality, len(outcomes))
	for i, s := range outcomes {
		qualities[i] = assessCandidate(s, focus)
	}
	var leaders []candidateQuality
	for _, q := range qualities {
		rank := 1
		for _, other := range qualities {
			if other.dominates(q) {
				rank++
			}
		}
		if rank == 1 {
			leaders = append(leaders, q)
		}
		ranking.Candidates = append(ranking.Candidates, report.RankedCandidate{Candidate: q.name, Rank: rank, Reasons: q.reasons})
	}
	slices.SortStableFunc(ranking.Candidates, func(a, b report.RankedCandidate) int { return a.Rank - b.Rank })
	if len(leaders) == 1 && leaders[0].status == 0 && len(outcomes) > 1 {
		ranking.Winner = leaders[0].name
	} else {
		ranking.Reasons = append(ranking.Reasons, "No unique passing choice among multiple candidates. Inspect ties, trade-offs or unavailable results.")
	}
	return ranking
}
