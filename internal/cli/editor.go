package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
)

// LSP runs a single ordered stream. Neither reports nor command output may be
// written to stdout alongside the JSON-RPC frames.
func runLSP(args []string, build BuildInfo) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(os.Stderr, "Usage: solidlint lsp [-analysis auto|syntax|types] [-profile name] [-config path] [-baseline path] [analysis flags]\nServe saved Go files over stdio. See docs/editor.md.")
		return 0
	}
	options, err := commandOptions("lsp", args)
	if err != nil {
		return optionExit(err)
	}
	for name := range options.set {
		switch name {
		case "rules", "profile", "enable-checks", "analysis", "tests", "config", "cache", "cache-dir", "threshold", "baseline", "baseline-stale", "baseline-expired":
		default:
			if !slices.Contains(legacyThresholdFlags, name) {
				return configUsageError("unsupported lsp flag -" + name)
			}
		}
	}
	if len(options.paths) != 1 || options.paths[0] != "." {
		return configUsageError("lsp takes workspace roots from the editor")
	}
	options.quiet = true
	server := editorServer{options: options, build: build, out: os.Stdout}
	return server.serve(os.Stdin)
}

type editorServer struct {
	options checkOptions
	build   BuildInfo
	out     io.Writer
	roots   []*editorWorkspace
	stopped bool
}

type editorMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type editorParams struct {
	RootURI          string
	RootPath         string
	WorkspaceFolders []struct{ URI string }
	TextDocument     struct {
		URI     string
		Version *int
		Text    *string
	}
	Text           *string
	ContentChanges []struct{ Text *string }
	Position       editorPosition
	Range          editorRange
	Context        struct{ Only []string }
	Query          string
}

type editorObject = map[string]any

func readEditorFrame(r *bufio.Reader) ([]byte, error) {
	length := -1
	for n := 0; ; n++ {
		line, err := r.ReadSlice('\n')
		if err != nil {
			if errors.Is(err, io.EOF) && (n > 0 || len(line) != 0) {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, err
		}
		if n > 64 || !strings.HasSuffix(string(line), "\r\n") {
			return nil, errors.New("invalid LSP header")
		}
		if len(line) == 2 {
			break
		}
		key, value, ok := strings.Cut(string(line), ":")
		if !ok {
			return nil, errors.New("invalid LSP header field")
		}
		if strings.EqualFold(key, "Content-Length") {
			size, parseErr := strconv.ParseUint(strings.TrimSpace(value), 10, 32)
			if length >= 0 || parseErr != nil || size > 16<<20 {
				return nil, errors.New("invalid LSP content length")
			}
			length = int(size)
		}
	}
	if length < 0 {
		return nil, errors.New("missing LSP content length")
	}
	body := make([]byte, length)
	_, err := io.ReadFull(r, body)
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return body, err
}

func (s *editorServer) send(message editorObject) error {
	message["jsonrpc"] = "2.0"
	body, err := json.Marshal(message)
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(s.out, "Content-Length: %d\r\n\r\n", len(body)); err != nil {
		return err
	}
	_, err = s.out.Write(body)
	return err
}

func (s *editorServer) reject(id json.RawMessage, code int, message string) error {
	if id == nil {
		return nil // Never reply to a notification.
	}
	return s.send(editorObject{"id": id, "error": editorObject{"code": code, "message": message}})
}

func validEditorID(id json.RawMessage) bool {
	if id == nil || id[0] == '"' {
		return true
	}
	_, err := strconv.ParseInt(string(id), 10, 64)
	return err == nil
}

func (s *editorServer) serve(in io.Reader) int {
	reader := bufio.NewReader(in)
	for {
		body, err := readEditorFrame(reader)
		if errors.Is(err, io.EOF) {
			return 0
		}
		var req editorMessage
		switch {
		case err != nil:
			return configUsageError(err.Error())
		case !json.Valid(body):
			err = s.reject(json.RawMessage("null"), -32700, "Parse error")
		case json.Unmarshal(body, &req) != nil || req.JSONRPC != "2.0" || req.Method == "" || !validEditorID(req.ID):
			err = s.reject(json.RawMessage("null"), -32600, "Invalid Request")
		case req.Method == "exit" && req.ID == nil:
			if s.stopped {
				return 0
			}
			return 1
		default:
			err = s.dispatch(req)
		}
		if err != nil {
			return configUsageError(err.Error())
		}
	}
}

func (s *editorServer) dispatch(req editorMessage) error {
	if s.stopped {
		return s.reject(req.ID, -32600, "Server has shut down")
	}
	if req.Method != "initialize" && len(s.roots) == 0 {
		return s.reject(req.ID, -32002, "Server not initialized")
	}
	var params editorParams
	if len(req.Params) > 0 && json.Unmarshal(req.Params, &params) != nil {
		return s.reject(req.ID, -32602, "Invalid params")
	}
	if req.ID == nil {
		return s.notify(req.Method, params)
	}
	var result any
	switch req.Method {
	case "initialize":
		if len(s.roots) != 0 {
			return s.reject(req.ID, -32600, "Already initialized")
		}
		if err := s.initialize(params); err != nil {
			return s.reject(req.ID, -32602, err.Error())
		}
		result = editorObject{
			"serverInfo": editorObject{"name": "solidlint", "version": s.build.Version},
			"capabilities": editorObject{
				"textDocumentSync": editorObject{"openClose": true, "change": 1, "save": editorObject{"includeText": true}},
				"hoverProvider":    true, "definitionProvider": true, "workspaceSymbolProvider": true,
				"codeActionProvider": editorObject{"codeActionKinds": []string{"quickfix"}},
			},
		}
	case "shutdown":
		s.stopped = true
	case "workspace/symbol":
		result = s.symbols(params.Query)
	case "textDocument/hover", "textDocument/definition", "textDocument/codeAction":
		if root, path := s.workspace(params.TextDocument.URI); root != nil {
			result = root.lookup(req.Method, path, params)
		}
	default:
		return s.reject(req.ID, -32601, "Method not found")
	}
	return s.send(editorObject{"id": req.ID, "result": result})
}
