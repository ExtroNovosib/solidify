package analyzer

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestQueryProjectionDoesNotChangeRelationshipJSON(t *testing.T) {
	idx, _ := relationshipFixture(t, map[string]string{
		"api.go": `package fixture
type Port interface { Count() int }
type Database struct{}
func (Database) Count() int { return 1 }
func Use(p Port) int { return p.Count() }
var Default = Database{}
`,
	}, DefaultConfig())
	if len(idx.Queries.Symbols) != 6 || len(idx.Queries.Edges) == 0 {
		t.Fatalf("missing projection %+v", idx.Queries)
	}
	calls := 0
	for _, e := range idx.Queries.Edges {
		if strings.HasSuffix(e.From, ".Use") && strings.HasSuffix(e.To, ".Port.Count") && e.Kind == "call" {
			calls++
			if e.Site.Line != 5 || e.Potential {
				t.Errorf("wrong call evidence %+v", e)
			}
		}
	}
	if calls != 1 {
		t.Errorf("want one directional edge, got %+v", idx.Queries.Edges)
	}
	wire, err := json.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	idx.Queries = QueryIndex{}
	original, err := json.Marshal(idx)
	if err != nil || string(wire) != string(original) {
		t.Fatalf("query facts leaked into relationship index: %v", err)
	}
}
