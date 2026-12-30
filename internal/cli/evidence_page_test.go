package cli

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ExtroNovosib/solidify/internal/review"
)

func TestEvidencePageSchema(t *testing.T) {
	dir := mcpFixture(t)
	c := workflowSchemas(t)
	name := "schemas/solidlint-page-v1.schema.json"
	if err := c.AddResource("https://github.com/ExtroNovosib/solidify/"+name, strings.NewReader(string(workflowRead(t, name)))); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"edit-context", "-symbol=Port"}, {"plan-change", "-symbol=Port", "-operation=split_interface"},
		{"rules"}, {"blast-radius", "-symbol=Port"}, {"similar", "-symbol=Port"}, {"affected-tests", "-from=HEAD"},
	} {
		out := invokeCode(t, 0, append(args, "-format=json", "-max-bytes=2000", dir)...)
		if len(out.stdout) > 2000 {
			t.Fatal("over budget", len(out.stdout))
		}
		checkWorkflowSchema(t, c, "page", out.stdout, func(obj map[string]any) { obj["returned"] = -1 })
	}
	for _, args := range [][]string{{"rules", "-limit=0"}, {"similar", "-line=2"}, {"edit-context", "-file=../bad.go", "-line=1"}, {"rules", "-view=bad"}, {"rules", "-max-tokens=1"}, {"plan-change", "-operation=bad", "-symbol=Port"}, {"blast-radius", "-symbol=Port", "-from=HEAD"}, {"affected-tests", "-write-baseline=bad.json"}} {
		invokeCode(t, 2, append(args, dir)...)
	}
}

func TestEvidencePages(t *testing.T) {
	data := strings.Repeat("ø\n\t<&😀", 1000)
	rows := []review.Record{{Section: "test", Ref: "long", Value: map[string]any{"text": data, "numbers": []int{12, 34}}}}
	for i := range 400 {
		rows = append(rows, review.Record{Section: "symbols", Ref: fmt.Sprintf("module.S%03d", i), Value: "<quoted>"})
	}
	opts, _ := pageSettings("summary", "", "", 3, 800, 1024)
	full, err := preparePage(evidencePage{ResultID: "id"}, rows, opts)
	if err != nil {
		t.Fatal(err)
	}
	refs := map[string]bool{}
	var text strings.Builder
	for {
		page, e := full.page(opts)
		if e != nil {
			t.Fatal(e)
		}
		raw, _ := json.Marshal(page)
		if len(raw) > 800 || page.Returned > 3 || page.Returned+page.Omitted != page.Total {
			t.Fatal(page)
		}
		for _, r := range page.Records {
			if refs[r.Ref] {
				t.Fatal("duplicate", r.Ref)
			}
			refs[r.Ref] = true
			if strings.Contains(r.Ref, "/text") {
				text.WriteString(r.Value.(string))
			}
		}
		opts.cursor = page.Cursor
		if opts.cursor == "" {
			break
		}
	}
	if text.String() != data || len(refs) != full.Total || !refs["module.S399"] {
		t.Fatal("lost evidence")
	}
	opts.cursor = "other:7"
	if _, err = full.page(opts); err == nil {
		t.Fatal("accepted wrong result")
	}
	opts.sections = "missing"
	if _, err = preparePage(evidencePage{}, rows, opts); err == nil {
		t.Fatal("accepted missing section")
	}
}

func TestEvidenceCLICursor(t *testing.T) {
	dir := mcpFixture(t)
	args := []string{"edit-context", "-symbol=Port", "-format=json", "-limit=1", "-cache-dir=" + t.TempDir(), dir}
	out := invokeCode(t, 0, args...)
	var page evidencePage
	if err := json.Unmarshal([]byte(out.stdout), &page); err != nil || page.Cursor == "" {
		t.Fatal(err, out.stdout)
	}
	next := append(slices.Clone(args), "-cursor="+page.Cursor)
	invokeCode(t, 0, next...)
	workflowFile(t, filepath.Join(dir, "extra.go"), "package clifixture\nconst Unrelated=1\n")
	invokeCode(t, 2, next...)
}

func TestMCPPageInputs(t *testing.T) {
	dir := mcpFixture(t)
	c := startMCP(t, dir)
	before := filepath.Join(dir, "before.json")
	invokeCode(t, 0, "snapshot", "-cache=false", "-out", before, dir)
	args := mcpObject{"before": "before.json", "limit": 1}
	page := c.call(t, "verify_changes", args)
	if page["cursor"] == nil {
		t.Fatal(page)
	}
	args["cursor"] = page["cursor"]
	c.call(t, "verify_changes", args)
	workflowFile(t, before, "{}")
	mcpReject(t, c, "verify_changes", args)
}

func TestEvidenceOversizeFallback(t *testing.T) {
	large := make([]string, 2500)
	for i := range large {
		large[i] = strings.Repeat("<a>", 100)
	}
	if legacyFits(large) {
		t.Fatal("over-limit response accepted")
	}
	opts, _ := pageSettings("full", "", "", -1, 0, 0)
	full, err := preparePage(evidencePage{ResultID: "id"}, []review.Record{{Section: "examples", Ref: "a", Value: large}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for {
		page, e := full.page(opts)
		if e != nil || !legacyFits(page) {
			t.Fatal(e)
		}
		count += page.Returned
		if page.Cursor == "" {
			break
		}
		opts.cursor = page.Cursor
	}
	if count != len(large) {
		t.Fatal(count)
	}
}

func TestReviewStateDelivery(t *testing.T) {
	s := reviewState{ttl: time.Minute, capacity: 128}
	stage := func(id string, ok bool) {
		d, e := s.stage(id, "", map[string]any{id: "session"})
		if e != nil {
			t.Fatal(e)
		}
		d.(pendingDelivery).finish(ok)
	}
	stage("a", true)
	stage("b", false)
	if _, e := retainedValue[string](&s, "b", false); e == nil {
		t.Fatal("cancelled entry published")
	}
	if _, e := retainedValue[string](&s, "a", true); e != nil {
		t.Fatal(e)
	}
	if _, e := retainedValue[string](&s, "a", true); e == nil {
		t.Fatal("concurrent write")
	}
	if _, e := s.stage("large", "a", map[string]any{"a": strings.Repeat("x", 130)}); e == nil {
		t.Fatal("oversized session accepted")
	}
	s.release("a")
	if _, e := retainedValue[string](&s, "a", false); e != nil {
		t.Fatal("lost earlier delivery", e)
	}
	s.entries["a"].used = time.Now().Add(-2 * time.Minute)
	if _, e := retainedValue[string](&s, "a", false); e == nil || s.used != 0 {
		t.Fatal("expired state retained")
	}
}

func mcpReject(t *testing.T, c *mcpClient, name string, args mcpObject) {
	t.Helper()
	result := c.request(t, "tools/call", mcpObject{"name": name, "arguments": args})
	if result["isError"] != true {
		t.Fatalf("expected rejection %.500v", result)
	}
}

func TestMCPBoundedQueries(t *testing.T) {
	dir := mcpFixture(t)
	c := startMCP(t, dir)
	args := mcpObject{"view": "summary", "sections": []string{"symbols"}, "limit": 1, "maxTokens": 950}
	first := c.call(t, "get_architecture_context", args)
	if first["cursor"] == nil || first["returned"] != float64(1) {
		t.Fatal(first)
	}
	visited := map[string]bool{}
	page := first
	for {
		raw, _ := json.Marshal(page)
		if len(raw) > 950 {
			t.Fatal("oversized page", string(raw))
		}
		for _, item := range page["records"].([]any) {
			ref := item.(mcpObject)["ref"].(string)
			if visited[ref] {
				t.Fatal("duplicate", ref)
			}
			visited[ref] = true
		}
		if page["cursor"] == nil {
			break
		}
		args["cursor"] = page["cursor"]
		page = c.call(t, "get_architecture_context", args)
	}
	if len(visited) != int(first["total"].(float64)) {
		t.Fatal(visited)
	}
	wrong := maps.Clone(args)
	wrong["limit"] = 2
	mcpReject(t, c, "get_architecture_context", wrong)
	for _, bad := range []mcpObject{{"line": 1.5}, {"symbol": "Port", "limit": 0}, {"symbol": "Port", "maxBytes": "500"}, {"symbol": "Port", "file": "a.go"}, {"symbol": "Port", "sections": []any{1}}} {
		mcpReject(t, c, "get_edit_context", bad)
	}
	for _, name := range slices.Sorted(maps.Keys(queryCommands)) {
		a := mcpObject{"symbol": "Port", "view": "detail"}
		if name == "plan_change" {
			a["operation"] = "split_interface"
		}
		out := c.call(t, name, a)
		if out["coverage"] == nil || out["records"] == nil {
			t.Fatal(out)
		}
	}
	workflowFile(t, filepath.Join(dir, "more.go"), "package clifixture\ntype NewType struct{}\n")
	mcpReject(t, c, "get_architecture_context", args)
	delete(args, "cursor")
	args["since"] = first["resultId"]
	delta := c.call(t, "get_architecture_context", args)
	if delta["total"] != float64(1) || !strings.Contains(fmt.Sprint(delta), "NewType") {
		t.Fatal(delta)
	}
}

func TestMCPReviewLifetime(t *testing.T) {
	dir := mcpFixture(t)
	c := startMCP(t, dir)
	a := c.call(t, "begin_review", mcpObject{"from": "HEAD"})
	b := c.call(t, "begin_review", mcpObject{})
	if a["sessionId"] == nil || a["sessionId"] == b["sessionId"] {
		t.Fatal(a, b)
	}
	args := mcpObject{"sessionId": a["sessionId"]}
	other := mcpObject{"sessionId": b["sessionId"]}
	initial := c.call(t, "review_changes", args)
	if initial["verdict"] != "PASS" {
		t.Fatal(initial)
	}
	mcpReject(t, c, "compare_candidates", mcpObject{"sessionId": a["sessionId"], "candidates": []string{"../outside.patch"}})
	workflowFile(t, filepath.Join(dir, "candidate.diff"), "--- /dev/null\n+++ b/new.go\n@@ -0,0 +1 @@\n+package clifixture\n")
	candidates := c.call(t, "compare_candidates", mcpObject{"sessionId": a["sessionId"], "candidates": []string{"candidate.diff"}, "view": "full"})
	if !strings.Contains(fmt.Sprint(candidates), "PASS") {
		t.Fatal(candidates)
	}
	workflowFile(t, filepath.Join(dir, "more.go"), "package clifixture\ntype Extra interface{A();B();C();D();E();F();G();H();I()}\n")
	changed := c.call(t, "review_changes", args)
	if changed["verdict"] != "REGRESSION" {
		t.Fatal(changed)
	}
	if prev := c.call(t, "review_changes", mcpObject{"sessionId": a["sessionId"], "since": "previous"}); prev["verdict"] != "PASS" {
		t.Fatal(prev)
	}
	if symbol := c.call(t, "review_symbol", mcpObject{"sessionId": a["sessionId"], "symbol": "Extra"}); symbol["verdict"] != "REGRESSION" {
		t.Fatal(symbol)
	}
	c.call(t, "get_affected_tests", args)
	finish := c.call(t, "finish_review", args)
	if finish["verdict"] != "REGRESSION" || !strings.Contains(fmt.Sprint(finish), "impact") {
		t.Fatal(finish)
	}
	mcpReject(t, c, "review_changes", args)
	if still := c.call(t, "review_changes", other); still["verdict"] != "REGRESSION" {
		t.Fatal(still)
	}
}

func TestMCPIndependentReports(t *testing.T) {
	c := startMCP(t, mcpFixture(t))
	args := mcpObject{"from": "HEAD", "mode": "changed"}
	a := c.call(t, "check_changes", args)
	b := c.call(t, "check_changes", args)
	for _, result := range []mcpObject{a, b} {
		r := decodeMCPReview(t, result)
		c.call(t, "get_finding", mcpObject{"reportId": result["reportId"], "fingerprint": r.Findings[0].Fingerprint})
	}
}
