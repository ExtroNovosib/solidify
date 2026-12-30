package cli

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	mcpVersion      = "2025-11-25"
	mcpRequestLimit = 64 << 10
	mcpResultLimit  = 1 << 20
)

func runMCP(args []string, build BuildInfo) int {
	fs := flag.NewFlagSet("solidlint mcp", flag.ContinueOnError)
	root := fs.String("root", ".", "trusted Go workspace directory")
	analysis := fs.String("analysis", "auto", "analysis mode: auto, syntax or types")
	tests := fs.Bool("tests", false, "include test files")
	ttl := fs.Duration("session-ttl", 30*time.Minute, "expire inactive review state after this duration")
	maxMemory := fs.Int("session-mib", 128, "maximum retained review payload in MiB")
	if err := fs.Parse(args); err != nil {
		return optionExit(err)
	}
	if fs.NArg() != 0 {
		return configUsageError("mcp accepts flags only")
	}
	if *ttl <= 0 || *maxMemory < 1 || *maxMemory > 1024 {
		return configUsageError("expected a positive session TTL and 1–1024 MiB")
	}
	path, err := filepath.Abs(*root)
	if err == nil {
		path, err = filepath.EvalSymlinks(path)
	}
	if err != nil {
		return configUsageError(err.Error())
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		return configUsageError(err.Error())
	}
	defer func() { _ = dir.Close() }()
	options, err := parseCheckOptions([]string{"-analysis=" + *analysis, fmt.Sprintf("-tests=%t", *tests), "-cache=false", "-quiet", path})
	if err != nil {
		return optionExit(err)
	}
	workspace := mcpWorkspace{root: dir, options: options, build: build, state: reviewState{ttl: *ttl, capacity: 3 * *maxMemory << 18}}
	server := mcpServer{capacity: 4, version: cmp.Or(build.Version, "dev"), call: workspace.call, out: os.Stdout}
	if err = server.serve(os.Stdin); err != nil && !isBrokenPipe(err) {
		fmt.Fprintln(os.Stderr, "solidlint mcp:", err)
		return 2
	}
	return 0
}

type mcpObject = map[string]any

type mcpMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type mcpServer struct {
	version            string
	call               func(context.Context, string, map[string]string) (any, error)
	out                io.Writer
	initialized, ready bool
	// Keep the reader responsive without an unbounded queue.
	mu       sync.Mutex
	capacity int
	active   map[string]context.CancelFunc
	writes   error
	done     sync.WaitGroup
}

func (s *mcpServer) serve(in io.Reader) error {
	input := bufio.NewReaderSize(in, mcpRequestLimit)
	for {
		line, err := input.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = input.ReadSlice('\n')
			}
			s.reject(nil, -32600, "request exceeds 64 KiB")
		} else if len(line) > 0 {
			s.receive(line)
		}
		if err != nil {
			s.done.Wait()
			if errors.Is(err, io.EOF) {
				return s.writes
			}
			return err
		}
	}
}

func (s *mcpServer) receive(line []byte) {
	var msg mcpMessage
	if !utf8.Valid(line) || !json.Valid(line) {
		s.reject(nil, -32700, "parse error")
		return
	}
	if json.Unmarshal(line, &msg) != nil || msg.JSONRPC != "2.0" || msg.Method == "" || (msg.ID != nil && !validMCPID(msg.ID)) {
		s.reject(nil, -32600, "invalid request")
		return
	}
	if msg.ID == nil {
		s.notify(msg)
		return
	}
	if len(msg.Params) != 0 && msg.Params[0] != '{' {
		s.reject(msg.ID, -32602, "expected object parameters")
		return
	}
	switch msg.Method {
	case "ping":
		s.respond(msg.ID, mcpObject{})
	case "initialize":
		var p struct {
			ProtocolVersion string
			Capabilities    mcpObject
			ClientInfo      struct{ Name, Version string }
		}
		if s.initialized || json.Unmarshal(msg.Params, &p) != nil || p.ProtocolVersion == "" || p.Capabilities == nil || p.ClientInfo.Name == "" || p.ClientInfo.Version == "" {
			s.reject(msg.ID, -32602, "invalid initialization")
			return
		}
		s.initialized = true
		s.respond(msg.ID, mcpObject{"protocolVersion": mcpVersion, "capabilities": mcpObject{"tools": mcpObject{}}, "serverInfo": mcpObject{"name": "solidlint", "version": s.version}})
	default:
		if !s.ready {
			s.reject(msg.ID, -32600, "initialize first")
			return
		}
		switch msg.Method {
		case "tools/list":
			s.respond(msg.ID, mcpObject{"tools": mcpTools()})
		case "tools/call":
			s.start(msg)
		default:
			s.reject(msg.ID, -32601, "method not found")
		}
	}
}

func validMCPID(id json.RawMessage) bool {
	if len(id) == 0 || bytes.Equal(id, []byte("null")) {
		return false
	}
	var n int64
	return id[0] == '"' || json.Unmarshal(id, &n) == nil
}

func (s *mcpServer) notify(msg mcpMessage) {
	switch msg.Method {
	case "notifications/initialized":
		s.ready = s.initialized
	case "notifications/cancelled":
		var p struct{ RequestID json.RawMessage }
		if json.Unmarshal(msg.Params, &p) != nil {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if cancel := s.active[mcpIDKey(p.RequestID)]; cancel != nil {
			cancel()
		}
	}
}

func mcpIDKey(raw json.RawMessage) string {
	var id string
	if len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &id) == nil {
		return "s:" + id
	}
	return string(raw)
}

func (s *mcpServer) start(msg mcpMessage) {
	var p struct {
		Name      string
		Arguments json.RawMessage
	}
	if json.Unmarshal(msg.Params, &p) != nil || !slices.ContainsFunc(mcpCatalog, func(t mcpTool) bool { return t.name == p.Name }) {
		s.reject(msg.ID, -32602, "missing or unknown tool name")
		return
	}
	args, ok := parseMCPArgs(p.Arguments)
	if !ok || !validMCPCall(p.Name, args) {
		s.respond(msg.ID, mcpFailure("invalid arguments for "+p.Name+", see tools/list"))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := mcpIDKey(msg.ID)
	if s.active == nil {
		s.active = make(map[string]context.CancelFunc)
	}
	if s.active[key] != nil {
		s.write(msg.ID, "error", mcpObject{"code": -32600, "message": "duplicate active request ID"})
		return
	}
	if len(s.active) >= max(1, s.capacity) {
		s.write(msg.ID, "result", mcpFailure("workspace busy, retry after the current call"))
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.active[key] = cancel
	s.done.Go(func() {
		defer cancel()
		value, err := s.call(ctx, p.Name, args)
		delivery, staged := value.(pendingDelivery)
		if staged {
			value = delivery.value
		}
		var result mcpObject
		if ctx.Err() == nil {
			result = mcpResult(value, err)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.active, key)
		sent := ctx.Err() == nil && s.write(msg.ID, "result", result) && result["isError"] != true
		if staged {
			delivery.finish(sent)
		}
	})
}

func mcpFailure(message string) mcpObject {
	return mcpObject{"isError": true, "content": []mcpObject{{"type": "text", "text": message}}}
}

func mcpResult(value any, err error) mcpObject {
	if err != nil {
		return mcpFailure(err.Error())
	}
	data, err := json.Marshal(value)
	if err != nil {
		return mcpFailure("cannot encode result")
	}
	if len(data) > mcpResultLimit {
		return mcpFailure("result exceeds 1 MiB, narrow the request")
	}
	return mcpObject{"structuredContent": json.RawMessage(data), "content": []mcpObject{{"type": "text", "text": string(data)}}}
}

func (s *mcpServer) respond(id json.RawMessage, result any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.write(id, "result", result)
}

func (s *mcpServer) reject(id json.RawMessage, code int, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.write(id, "error", mcpObject{"code": code, "message": message})
}

func (s *mcpServer) write(id json.RawMessage, kind string, value any) bool {
	if s.writes != nil {
		return false
	}
	frame := mcpObject{"jsonrpc": "2.0", "id": id, kind: value}
	data, err := json.Marshal(frame)
	fits := len(data)+1 <= mcpResultLimit
	if err == nil && !fits {
		frame[kind] = mcpFailure("response exceeds 1 MiB, narrow the request")
		data, err = json.Marshal(frame)
	}
	if err == nil {
		_, err = s.out.Write(append(data, '\n'))
	}
	s.writes = err
	return fits && err == nil
}
