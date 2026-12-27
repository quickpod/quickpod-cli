// Package mcp is a small Model Context Protocol server: JSON-RPC 2.0 with the
// methods a tool server needs (initialize, ping, tools/list, tools/call), over
// stdio (one JSON message per line) or over HTTP (one POST per message, the
// answer as JSON; no sessions, no server-sent streams).
//
// It has no dependencies and keeps no state between messages, so the HTTP
// form can run behind a load balancer and holds nothing worth stealing.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// The protocol revisions this server answers. A client that asks for another
// one is offered the newest of these.
var protocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603

	// MaxMessageBytes bounds one incoming message.
	MaxMessageBytes = 1 << 20
)

// Tool is one tool: its description for the model and its handler.
type Tool struct {
	Name        string
	Title       string
	Description string
	// InputSchema is a JSON Schema object.
	InputSchema map[string]any
	// ReadOnly: the tool changes nothing. Destructive: it deletes something, or
	// ends or cuts short something that is running, or spends money (a client
	// then asks the person first).
	ReadOnly    bool
	Destructive bool
	Handler     func(ctx context.Context, args map[string]any) (any, error)
}

// ToolError is a failure the model should read and act on (a refused request,
// a missing argument). Any other error is reported without its text.
type ToolError struct{ Message string }

func (e *ToolError) Error() string { return e.Message }

// Errorf makes a ToolError.
func Errorf(format string, args ...any) error {
	return &ToolError{Message: fmt.Sprintf(format, args...)}
}

// Server answers MCP messages for one set of tools.
type Server struct {
	Name         string
	Version      string
	Instructions string
	Tools        []Tool
	// Logf, when set, gets one line per tool call and per internal error. It
	// is never given arguments or results.
	Logf func(format string, args ...any)
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func (s *Server) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

// HandleMessage answers one JSON-RPC message. It returns nil for a
// notification (a message without an id), which gets no answer.
func (s *Server) HandleMessage(ctx context.Context, raw []byte) []byte {
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "[") {
		// Batches were dropped from the protocol; one message at a time.
		return encode(response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{codeInvalidRequest, "batches are not supported: send one message at a time"}})
	}
	var req request
	if err := json.Unmarshal(raw, &req); err != nil {
		return encode(response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{codeParseError, "the message is not valid JSON"}})
	}
	isNotification := len(req.ID) == 0 || string(req.ID) == "null"
	if req.JSONRPC != "2.0" || req.Method == "" {
		if isNotification {
			return nil
		}
		return encode(response{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{codeInvalidRequest, "not a JSON-RPC 2.0 request"}})
	}
	result, rpcErr := s.dispatch(ctx, req)
	if isNotification {
		return nil
	}
	if rpcErr != nil {
		return encode(response{JSONRPC: "2.0", ID: req.ID, Error: rpcErr})
	}
	return encode(response{JSONRPC: "2.0", ID: req.ID, Result: result})
}

func encode(r response) []byte {
	out, err := json.Marshal(r)
	if err != nil {
		return []byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32603,"message":"internal error"}}`)
	}
	return out
}

func (s *Server) dispatch(ctx context.Context, req request) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		version := protocolVersions[0]
		for _, known := range protocolVersions {
			if known == params.ProtocolVersion {
				version = known
			}
		}
		result := map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": s.Name, "version": s.Version},
		}
		if s.Instructions != "" {
			result["instructions"] = s.Instructions
		}
		return result, nil
	case "ping":
		return map[string]any{}, nil
	case "notifications/initialized", "notifications/cancelled", "notifications/progress", "notifications/roots/list_changed":
		return map[string]any{}, nil
	case "tools/list":
		tools := make([]map[string]any, 0, len(s.Tools))
		for _, tool := range s.Tools {
			entry := map[string]any{
				"name":        tool.Name,
				"description": tool.Description,
				"inputSchema": tool.InputSchema,
				"annotations": map[string]any{
					"title":           tool.Title,
					"readOnlyHint":    tool.ReadOnly,
					"destructiveHint": tool.Destructive,
					"openWorldHint":   true,
				},
			}
			if tool.Title != "" {
				entry["title"] = tool.Title
			}
			tools = append(tools, entry)
		}
		return map[string]any{"tools": tools}, nil
	case "tools/call":
		return s.callTool(ctx, req.Params)
	}
	return nil, &rpcError{codeMethodNotFound, "method not found: " + req.Method}
}

func (s *Server) callTool(ctx context.Context, rawParams json.RawMessage) (any, *rpcError) {
	var params struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(rawParams, &params); err != nil || params.Name == "" {
		return nil, &rpcError{codeInvalidParams, "tools/call needs a name and an arguments object"}
	}
	var tool *Tool
	for i := range s.Tools {
		if s.Tools[i].Name == params.Name {
			tool = &s.Tools[i]
		}
	}
	if tool == nil {
		return nil, &rpcError{codeInvalidParams, "unknown tool: " + params.Name}
	}
	if params.Arguments == nil {
		params.Arguments = map[string]any{}
	}
	if err := checkArguments(tool.InputSchema, params.Arguments); err != nil {
		return toolResult(err.Error(), true), nil
	}
	result, err := tool.Handler(ctx, params.Arguments)
	if err != nil {
		var toolErr *ToolError
		if errors.As(err, &toolErr) {
			s.logf("tool %s refused", tool.Name)
			return toolResult(toolErr.Message, true), nil
		}
		s.logf("tool %s failed: %v", tool.Name, err)
		return toolResult("The tool failed. Try again; if it keeps failing, tell the person.", true), nil
	}
	s.logf("tool %s ok", tool.Name)
	text, encodeErr := json.MarshalIndent(result, "", " ")
	if encodeErr != nil {
		return toolResult("The tool's result could not be encoded.", true), nil
	}
	return toolResult(string(text), false), nil
}

func toolResult(text string, isError bool) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isError,
	}
}

// checkArguments holds a call to its tool's schema: no unknown argument, every
// required one present, and the simple types right. The handlers can then
// read arguments without checking each one again.
func checkArguments(schema map[string]any, args map[string]any) error {
	properties, _ := schema["properties"].(map[string]any)
	for name := range args {
		if _, known := properties[name]; !known {
			return Errorf("unknown argument %q", name)
		}
	}
	if required, ok := schema["required"].([]string); ok {
		for _, name := range required {
			if _, present := args[name]; !present {
				return Errorf("argument %q is required", name)
			}
		}
	}
	for name, value := range args {
		property, _ := properties[name].(map[string]any)
		want, _ := property["type"].(string)
		ok := true
		switch want {
		case "string":
			_, ok = value.(string)
		case "number":
			_, ok = value.(float64)
		case "integer":
			number, isNumber := value.(float64)
			ok = isNumber && number == float64(int64(number))
		case "boolean":
			_, ok = value.(bool)
		case "array":
			_, ok = value.([]any)
		case "object":
			_, ok = value.(map[string]any)
		}
		if !ok {
			return Errorf("argument %q must be of type %s", name, want)
		}
		if choices, has := property["enum"].([]string); has {
			text, _ := value.(string)
			found := false
			for _, choice := range choices {
				found = found || choice == text
			}
			if !found {
				return Errorf("argument %q must be one of: %s", name, strings.Join(choices, ", "))
			}
		}
	}
	return nil
}

// ServeStdio answers messages from in, one per line, on out, until in ends.
func (s *Server) ServeStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	reader := bufio.NewReaderSize(in, 64*1024)
	writer := bufio.NewWriter(out)
	for {
		line, err := readLine(reader, MaxMessageBytes)
		if len(strings.TrimSpace(string(line))) > 0 {
			if answer := s.HandleMessage(ctx, line); answer != nil {
				if _, werr := writer.Write(append(answer, '\n')); werr != nil {
					return werr
				}
				if werr := writer.Flush(); werr != nil {
					return werr
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// readLine reads one line of at most limit bytes; a longer line is dropped
// and comes back as an (invalid) empty object so the caller answers an error.
func readLine(reader *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	tooLong := false
	for {
		part, err := reader.ReadSlice('\n')
		if !tooLong {
			line = append(line, part...)
			if len(line) > limit {
				tooLong = true
				line = nil
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if tooLong {
			return []byte(`{"jsonrpc":"2.0","id":null,"method":""}`), err
		}
		return line, err
	}
}
