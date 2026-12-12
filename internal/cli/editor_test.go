package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

type editorReply struct {
	ID     json.RawMessage
	Result json.RawMessage
	Method string
	Error  struct{ Code int }
	Params struct {
		URI         string
		Version     int
		Diagnostics []struct {
			Code, Source       string
			Severity           int
			Range              editorRange
			Data               struct{ Fingerprint, Subject string }
			RelatedInformation []editorRelated
		}
	}
}

// Use wire frames, including a multibyte body, for both directions.
func exchangeEditor(t *testing.T, s *editorServer, messages ...editorObject) []editorReply {
	t.Helper()
	var in, out bytes.Buffer
	s.out = &out
	for _, msg := range messages {
		msg["jsonrpc"] = "2.0"
		body, err := json.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&in, "Content-Type: application/vscode-jsonrpc; charset=utf-8\r\ncontent-length: %d\r\n\r\n%s", len(body), body)
	}
	if code := s.serve(&in); code != 0 {
		t.Fatalf("exit %d, output %.300s", code, out.String())
	}
	var replies []editorReply
	r := bufio.NewReader(&out)
	for {
		body, err := readEditorFrame(r)
		if errors.Is(err, io.EOF) {
			return replies
		}
		var reply editorReply
		if err != nil || json.Unmarshal(body, &reply) != nil {
			t.Fatalf("invalid frame %v %.300s", err, body)
		}
		replies = append(replies, reply)
	}
}

func editorTestServer(t *testing.T, dir string) *editorServer {
	t.Helper()
	options, err := parseCheckOptions([]string{"-analysis=syntax", "-cache=false", "-quiet"})
	if err != nil {
		t.Fatal(err)
	}
	server := &editorServer{options: options, build: BuildInfo{Version: "test"}}
	reply := exchangeEditor(t, server, editorObject{"method": "initialize", "id": "hello", "params": editorObject{"rootUri": editorURI(dir)}})
	if len(reply) != 1 || string(reply[0].ID) != `"hello"` || !bytes.Contains(reply[0].Result, []byte("codeActionProvider")) {
		t.Fatal(reply)
	}
	return server
}

func TestEditorSavedFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sample #1")
	path := filepath.Join(dir, "client.go")
	uri := editorURI(path)
	const check = "SOLID-I/fat-interface"
	const reason = "//solidlint:reason Legacy RPC contract"
	const source = "package sample\n" + reason + "\ntype /* 😀 */ Wide interface { A(); B(); C() }\n"
	workflowFile(t, filepath.Join(dir, "go.mod"), "module sample\n\ngo 1.25.0\n")
	workflowFile(t, filepath.Join(dir, ".solidlint.yml"), "enabled_rules: [I]\nthresholds:\n  max_interface_methods: 2\nseverity:\n  "+check+": error\n")
	workflowFile(t, path, source)
	s := editorTestServer(t, dir)
	td := editorObject{"uri": uri}
	pos := editorPosition{2, 14}
	at := editorObject{"textDocument": td, "position": pos}
	actions := editorObject{"method": "textDocument/codeAction", "id": 4, "params": editorObject{
		"textDocument": td, "range": editorRange{pos, pos}, "context": editorObject{"diagnostics": []editorObject{}},
	}}
	open := editorObject{"method": "textDocument/didOpen", "params": editorObject{"textDocument": editorObject{"uri": uri, "version": 1, "text": source}}}
	replies := exchangeEditor(t, s, open,
		editorObject{"method": "textDocument/hover", "id": 2, "params": at},
		editorObject{"method": "workspace/symbol", "id": 3, "params": editorObject{"query": "wide"}}, actions)
	if len(replies) != 4 || replies[0].Method != "textDocument/publishDiagnostics" || len(replies[0].Params.Diagnostics) != 1 {
		t.Fatalf("replies %+v", replies)
	}
	d := replies[0].Params.Diagnostics[0]
	if replies[0].Params.URI != uri || d.Range.Start != pos || d.Code != check || d.Source != "solidlint" || d.Severity != 1 || len(d.Data.Fingerprint) != 64 {
		t.Fatalf("diagnostic %+v", d)
	}
	meta, _ := analyzer.CheckMetadata(analyzer.CheckISPFatInterface)
	if !bytes.Contains(replies[1].Result, []byte(checkGuidance(meta).remediation)) || !bytes.Contains(replies[2].Result, []byte(uri)) {
		t.Fatalf("hover %s, symbols %s", replies[1].Result, replies[2].Result)
	}
	var fixes []struct {
		Edit struct {
			DocumentChanges []struct {
				TextDocument struct {
					URI     string
					Version int
				}
				Edits []struct {
					Range   editorRange
					NewText string
				}
			}
		}
	}
	if err := json.Unmarshal(replies[3].Result, &fixes); err != nil || len(fixes) != 1 || len(fixes[0].Edit.DocumentChanges) != 1 {
		t.Fatalf("fixes %s, error %v", replies[3].Result, err)
	}
	change := fixes[0].Edit.DocumentChanges[0]
	if change.TextDocument.URI != uri || change.TextDocument.Version != 1 || len(change.Edits) != 1 || string(workflowRead(t, path)) != source {
		t.Fatal(change)
	}
	e := change.Edits[0]
	if e.NewText != "ignore "+check || e.Range != (editorRange{editorPosition{1, 12}, editorPosition{1, 18}}) {
		t.Fatal(e)
	}
	updated := strings.Replace(source, "reason", e.NewText, 1)
	replies = exchangeEditor(t, s, editorObject{"method": "textDocument/didChange", "params": editorObject{
		"textDocument": editorObject{"uri": uri, "version": 2}, "contentChanges": []editorObject{{"text": updated}},
	}}, actions)
	if len(replies) != 2 || replies[0].Params.Version != 2 || len(replies[0].Params.Diagnostics) != 0 || string(replies[1].Result) != "null" {
		t.Fatal(replies)
	}
	workflowFile(t, path, updated)
	replies = exchangeEditor(t, s,
		editorObject{"method": "textDocument/didSave", "params": editorObject{"textDocument": td, "text": updated}},
		editorObject{"method": "textDocument/didClose", "params": editorObject{"textDocument": td}},
		editorObject{"method": "shutdown", "id": 0}, editorObject{"method": "exit"})
	if len(replies) != 3 || string(replies[2].ID) != "0" || string(replies[2].Result) != "null" {
		t.Fatal(replies)
	}
	for _, reply := range replies[:2] {
		if reply.Method != "textDocument/publishDiagnostics" || reply.Params.Diagnostics == nil || len(reply.Params.Diagnostics) > 0 {
			t.Fatal(reply)
		}
	}
}

func TestEditorRelatedAndIsolation(t *testing.T) {
	dir := t.TempDir()
	path, other := filepath.Join(dir, "a.go"), filepath.Join(dir, "b.go")
	source := "package p\n//solidlint:reason Legacy RPC contract\ntype A interface{}\n"
	workflowFile(t, path, source)
	workflowFile(t, other, "package p\ntype B interface{}\n")
	version := 5
	w := &editorWorkspace{dir: dir, open: map[string]*editorDocument{
		path: {uri: editorURI(path), version: &version, text: &source},
	}, findings: make(map[string][]editorFinding)}
	i := analyzer.Issue{Check: analyzer.CheckISPFatInterface, Pos: token.Position{Filename: path, Line: 3, Column: 6}, Severity: analyzer.SeverityNote}
	i.Related = []analyzer.RelatedLocation{
		{Pos: token.Position{Filename: other, Line: 2, Column: 6}, Message: "other declaration"},
		{Pos: token.Position{Filename: filepath.Join(t.TempDir(), "outside.go"), Line: 1, Column: 1}},
	}
	w.index([]analyzer.Issue{i})
	p := editorParams{Position: editorPosition{2, 5}}
	loc := w.lookup("textDocument/definition", path, p).([]editorLocation)
	diag := w.findings[path][0].diagnostic()
	if len(loc) != 1 || loc[0].URI != editorURI(other) || loc[0].Range.Start != (editorPosition{1, 5}) || diag["severity"] != 3 || len(diag["relatedInformation"].([]editorRelated)) != 1 {
		t.Fatal(loc, diag)
	}
	otherSite := i
	otherSite.Identity = "another finding hidden by a baseline"
	w.sites = []analyzer.Issue{i, otherSite}
	if w.suppression(path, i) != nil {
		t.Fatal("unsafe edit in shared suppression scope")
	}
	w.sites = []analyzer.Issue{i}
	workflowFile(t, path, source+"// external change\n")
	if w.suppression(path, i) != nil {
		t.Fatal("edit for stale source")
	}
}

func TestEditorProtocolErrors(t *testing.T) {
	for _, raw := range []string{"Content-Length: 1\r\n\r\n", "Header: 2\r\n\r\n", "Content-Length: 999999999\r\n\r\n", "Content-Length: 2\r\nContent-Length: 1\r\n\r\n{}"} {
		if _, err := readEditorFrame(bufio.NewReader(strings.NewReader(raw))); err == nil {
			t.Fatalf("accepted invalid frame %q", raw)
		}
	}
	for _, reason := range []string{"   ", "TODO", "TODO add reason", "legacy\n// override", "<reason here>"} {
		if editorReason(reason) {
			t.Fatalf("accepted reason %q", reason)
		}
	}
	server := &editorServer{}
	replies := exchangeEditor(t, server, editorObject{"method": "workspace/symbol", "id": 1},
		editorObject{"method": "initialize", "id": 2, "params": editorObject{"rootUri": "https://example.com"}},
		editorObject{"method": "initialize", "id": 3, "params": editorObject{"workspaceFolders": []editorObject{{"uri": editorURI(t.TempDir())}, {"uri": editorURI(t.TempDir())}}}},
		editorObject{"method": "unknown"}, editorObject{"method": "unknown", "id": 4},
		editorObject{"method": "shutdown", "id": 5}, editorObject{"method": "workspace/symbol", "id": 6})
	if len(replies) != 6 || replies[0].Error.Code != -32002 || replies[1].Error.Code != -32602 || len(server.roots) != 2 || replies[3].Error.Code != -32601 || replies[5].Error.Code != -32600 {
		t.Fatal(replies)
	}
}

func TestEditorPolicyRefreshAndFailedScan(t *testing.T) {
	dir := t.TempDir()
	path, cfg := filepath.Join(dir, "p.go"), filepath.Join(dir, ".solidlint.yml")
	const source = "package p\ntype Port interface {A(); B(); C()}\n"
	const narrow = "thresholds:\n  max_interface_methods: 2\n"
	workflowFile(t, filepath.Join(dir, "go.mod"), "module sample\n\ngo 1.25.0\n")
	workflowFile(t, path, source)
	workflowFile(t, cfg, narrow)
	s := editorTestServer(t, dir)
	td := editorObject{"uri": editorURI(path), "text": source, "version": 1}
	request := func(method string) []editorReply {
		return exchangeEditor(t, s, editorObject{"method": method, "params": editorObject{"textDocument": td, "text": source}})
	}
	if r := request("textDocument/didOpen"); len(r) != 1 || len(r[0].Params.Diagnostics) != 1 {
		t.Fatal(r)
	}
	for _, test := range []struct {
		config string
		want   int
		broken bool
	}{
		{"thresholds:\n  max_interface_methods: 4\n", 0, false},
		{narrow, 1, false},
		{"invalid_option: yes\n", 0, true},
		{narrow, 1, false},
	} {
		workflowFile(t, cfg, test.config)
		r := request("textDocument/didSave")
		if test.broken {
			if len(r) < 1 || r[0].Method != "window/logMessage" {
				t.Fatal(r)
			}
			r = r[1:]
		}
		if len(r) != 1 || r[0].Method != "textDocument/publishDiagnostics" || len(r[0].Params.Diagnostics) != test.want {
			t.Fatalf("config %q, responses %+v", test.config, r)
		}
	}
}
