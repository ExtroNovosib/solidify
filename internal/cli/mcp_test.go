package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ExtroNovosib/solidify/internal/report"
)

func TestMCPProtocol(t *testing.T) {
	var out bytes.Buffer
	server := mcpServer{out: &out, call: func(ctx context.Context, _ string, _ map[string]string) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	input := strings.Join([]string{
		"{", strings.Repeat("X", mcpRequestLimit),
		`{"jsonrpc":"2.0","id":null,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"unknown","capabilities":{},"clientInfo":{"name":"client","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"missing"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_architecture_context","arguments":{"path":"/"}}}`,
		`{"jsonrpc":"2.0","id":"cancel","method":"tools/call","params":{"name":"get_architecture_context"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"get_architecture_context"}}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"cancel"}}`,
		`{"jsonrpc":"2.0","id":6,"method":"ping"}`,
	}, "\n")
	if err := server.serve(strings.NewReader(input)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	want := []string{"-32700", "-32600", "-32600", "-32600", mcpVersion, "-32602", "invalid arguments", "workspace busy", `"id":6`}
	if len(lines) != len(want) {
		t.Fatalf("unexpected responses: %s", out.String())
	}
	for i, s := range want {
		if !json.Valid([]byte(lines[i])) || !strings.Contains(lines[i], s) {
			t.Errorf("want %s in %s", s, lines[i])
		}
	}
	out.Reset()
	server.respond(json.RawMessage("7"), mcpResult(mcpObject{"value": strings.Repeat("a", mcpResultLimit/2)}, nil))
	if out.Len() > mcpResultLimit || !strings.Contains(out.String(), `"isError":true`) {
		t.Fatal("unbounded output")
	}
}

// Exercise the same Run dispatch, stdin and stdout as the installed command,
// using the current test executable so CLI and server build digests agree.
func TestMCPProcess(t *testing.T) {
	if root := os.Getenv("SOLIDLINT_TEST_MCP_ROOT"); root != "" {
		os.Exit(Run([]string{"mcp", "-root", root}, testBuild))
	}
}

type mcpClient struct {
	in  io.WriteCloser
	out *bufio.Reader
	id  int
}

func startMCP(t *testing.T, root string) *mcpClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMCPProcess$")
	cmd.Dir = filepath.Join("internal", "cli")
	cmd.Env = append(os.Environ(), "SOLIDLINT_TEST_MCP_ROOT="+root)
	var logs bytes.Buffer
	cmd.Stderr = &logs
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		if waitErr := cmd.Wait(); waitErr != nil {
			t.Errorf("mcp exit: %v %s", waitErr, logs.String())
		}
	})
	c := &mcpClient{in: in, out: bufio.NewReader(out)}
	got := c.request(t, "initialize", mcpObject{"protocolVersion": mcpVersion, "capabilities": mcpObject{}, "clientInfo": mcpObject{"name": "test", "version": "1"}})
	if got["protocolVersion"] != mcpVersion {
		t.Fatal(got)
	}
	if _, err = fmt.Fprintln(in, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); err != nil {
		t.Fatal(err)
	}
	return c
}

func (c *mcpClient) request(t *testing.T, method string, params mcpObject) mcpObject {
	t.Helper()
	c.id++
	if err := json.NewEncoder(c.in).Encode(mcpObject{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params}); err != nil {
		t.Fatal(err)
	}
	data, err := c.out.ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		JSONRPC string
		ID      int
		Result  mcpObject
	}
	if json.Unmarshal(data, &res) != nil || res.ID != c.id || res.JSONRPC != "2.0" || res.Result == nil || len(data) > mcpResultLimit {
		t.Fatalf("unexpected frame %.500s", data)
	}
	return res.Result
}

func (c *mcpClient) call(t *testing.T, name string, args mcpObject) mcpObject {
	t.Helper()
	r := c.request(t, "tools/call", mcpObject{"name": name, "arguments": args})
	obj, ok := r["structuredContent"].(mcpObject)
	if !ok || r["isError"] == true {
		t.Fatalf("%s: %.500v", name, r)
	}
	return obj
}

func sameMCPJSON(t *testing.T, got any, data []byte) {
	t.Helper()
	var want any
	if json.Unmarshal(data, &want) != nil || !reflect.DeepEqual(got, want) {
		actual, _ := json.Marshal(got)
		t.Fatalf("MCP %.900s differs from CLI %.900s", actual, data)
	}
}

func mcpFixture(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeCLIModule(t, dir, "")
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=Lint", "-c", "user.email=test@example.com", "commit", "-qm", "fixture"}} {
		if _, e := git(dir, []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}, args...); e != nil {
			t.Fatal(e)
		}
	}
	workflowFile(t, filepath.Join(dir, "added.go"), "package clifixture\ntype Port interface{A();B();C();D();E();F();G();H();I()}\n")
	return dir
}

func TestMCPStdio(t *testing.T) {
	dir := mcpFixture(t)
	c := startMCP(t, dir)
	list := c.request(t, "tools/list", mcpObject{})
	tools, ok := list["tools"].([]any)
	if !ok || len(tools) != 18 {
		t.Fatal(list)
	}
	for i, tool := range tools {
		if tool.(mcpObject)["name"] != mcpCatalog[i].name {
			t.Fatal(tool)
		}
	}
	before := filepath.Join(dir, "before.json")
	invokeCode(t, 0, "snapshot", "-cache=false", "-out", before, dir)
	for _, tc := range []struct {
		name, command, flag string
		args                mcpObject
	}{
		{"get_architecture_context", "context", "-symbol=Service", mcpObject{"kind": "symbol", "name": "Service"}},
		{"get_interface_usage", "context", "-interface=Port", mcpObject{"name": "Port"}},
		{"verify_changes", "verify", "-before=" + before, mcpObject{"before": "before.json"}},
		{"check_changes", "impact", "-from=HEAD", mcpObject{"from": "HEAD", "mode": "impact"}},
	} {
		got := c.call(t, tc.name, tc.args)
		cli := captureInvocation(t, []string{tc.command, "-format=json", "-cache=false", tc.flag, dir})
		if cli.code > 1 {
			t.Fatal(cli.stderr)
		}
		sameMCPJSON(t, got, []byte(cli.stdout))
	}
	path := filepath.Join(dir, "review.json")
	var latest mcpObject
	for _, mode := range []string{"changed", "new"} {
		latest = c.call(t, "check_changes", mcpObject{"mode": mode, "from": "HEAD"})
		invokeCode(t, 1, "check", "-cache=false", "-"+mode+"-from=HEAD", "-agent-out", path, dir)
		sameMCPJSON(t, latest["review"], workflowRead(t, path))
	}
	r := readReview(t, path)
	if len(r.Findings) != 1 || len(r.Groups) == 0 {
		t.Fatal("missing groups", r)
	}
	fp := r.Findings[0].Fingerprint
	args := mcpObject{"reportId": latest["reportId"], "fingerprint": fp[:9]}
	explained := invokeCode(t, 0, "explain", fp, "-from-report", path, "-format=json")
	sameMCPJSON(t, c.call(t, "get_finding", args), []byte(explained.stdout))
	sameMCPJSON(t, c.call(t, "get_finding", mcpObject{"report": "review.json", "fingerprint": fp}), []byte(explained.stdout))
	grouped := c.call(t, "get_related_findings", args)
	advice := c.call(t, "suggest_refactoring", args)
	for _, pair := range [][2]any{{grouped["groups"], r.Related(fp)}, {grouped["findings"], r.Findings}, {advice["groups"], r.Related(fp)}, {advice["guidance"], r.Details[fp]}} {
		data, err := json.Marshal(pair[1])
		if err != nil {
			t.Fatal(err)
		}
		sameMCPJSON(t, pair[0], data)
	}
}

func TestMCPReadConfinement(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	outside := filepath.Join(t.TempDir(), "review.json")
	workflowFile(t, outside, "{}")
	if err = os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Skip(err)
	}
	for _, name := range []string{"link", outside, "../review.json", "."} {
		if _, err = mcpRead(root, name, io.ReadAll); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
}

func decodeMCPReview(t *testing.T, latest mcpObject) report.AgentReview {
	t.Helper()
	data, err := json.Marshal(latest["review"])
	if err != nil {
		t.Fatal(err)
	}
	r, err := report.ReadAgentReview(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestMCPSessions(t *testing.T) {
	dir := mcpFixture(t)
	a, b := startMCP(t, dir), startMCP(t, mcpFixture(t))
	scan := func(c *mcpClient) mcpObject {
		return c.call(t, "check_changes", mcpObject{"mode": "changed", "from": "HEAD"})
	}
	first, other := scan(a), scan(b)
	review := decodeMCPReview(t, first)
	if len(review.Findings) == 0 {
		t.Fatal("missing findings")
	}
	fp := review.Findings[0].Fingerprint
	args := mcpObject{"reportId": first["reportId"], "fingerprint": fp}
	stale := func(c *mcpClient) {
		t.Helper()
		res := c.request(t, "tools/call", mcpObject{"name": "get_finding", "arguments": args})
		if res["isError"] != true || !strings.Contains(fmt.Sprint(res), "stale") {
			t.Fatal(res)
		}
	}
	stale(b)
	a.call(t, "get_finding", args)
	broken := filepath.Join(dir, "added.go")
	original := string(workflowRead(t, broken))
	workflowFile(t, broken, original+"var _ Undefined\n")
	stale(a)
	bad := decodeMCPReview(t, scan(a))
	if len(bad.Stats.Warnings) == 0 {
		t.Fatal("missing type error")
	}
	workflowFile(t, broken, original)
	recovered := scan(a)
	fixed := decodeMCPReview(t, recovered)
	if len(fixed.Stats.Warnings) != 0 || len(fixed.Findings) != len(review.Findings) {
		t.Fatal(fixed.Stats.Warnings)
	}
	args["reportId"] = recovered["reportId"]
	workflowFile(t, filepath.Join(dir, ".solidlint.yml"), "thresholds:\n  max_interface_methods: 12\n")
	stale(a)
	configured := decodeMCPReview(t, scan(a))
	if configured.PolicyDigest == fixed.PolicyDigest || len(configured.Findings) >= len(fixed.Findings) {
		t.Fatal("policy change was ignored")
	}
	args["reportId"] = other["reportId"]
	b.call(t, "get_finding", args)
}

func TestMCPConcurrentCancellation(t *testing.T) {
	var out bytes.Buffer
	running := make(chan struct{}, 2)
	release := make(chan struct{})
	server := mcpServer{capacity: 2, out: &out, call: func(ctx context.Context, _ string, _ map[string]string) (any, error) {
		running <- struct{}{}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
			return mcpObject{"done": true}, nil
		}
	}}
	for _, id := range []string{"1", "2", "3"} {
		server.start(mcpMessage{ID: json.RawMessage(id), Params: json.RawMessage(`{"name":"get_architecture_context"}`)})
	}
	for range 2 {
		select {
		case <-running:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("calls did not overlap")
		}
	}
	server.notify(mcpMessage{Method: "notifications/cancelled", Params: json.RawMessage(`{"requestId":1}`)})
	close(release)
	server.done.Wait()
	got := out.String()
	if strings.Contains(got, `"id":1`) || !strings.Contains(got, `"id":2`) || !strings.Contains(got, `"id":3`) || !strings.Contains(got, "workspace busy") || !strings.Contains(got, "done") {
		t.Fatal(got)
	}
}

func TestMCPPipelinedScans(t *testing.T) {
	dir := mcpFixture(t)
	client := startMCP(t, dir)
	pending := map[int]string{}
	for _, name := range []string{"Port", "Service", "Port", "Service"} {
		client.id++
		pending[client.id] = name
		params := mcpObject{"name": "get_architecture_context", "arguments": mcpObject{"kind": "symbol", "name": name}}
		if err := json.NewEncoder(client.in).Encode(mcpObject{"jsonrpc": "2.0", "id": client.id, "method": "tools/call", "params": params}); err != nil {
			t.Fatal(err)
		}
	}
	for len(pending) > 0 {
		data, err := client.out.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		var frame struct {
			ID     int
			Result struct {
				StructuredContent struct {
					Index struct{ Symbols []struct{ Name string } }
				}
			}
		}
		if err = json.Unmarshal(data, &frame); err != nil {
			t.Fatal(err)
		}
		symbols := frame.Result.StructuredContent.Index.Symbols
		if len(symbols) != 1 || symbols[0].Name != pending[frame.ID] {
			t.Fatalf("incorrect response %.450s", data)
		}
		delete(pending, frame.ID)
	}
}
