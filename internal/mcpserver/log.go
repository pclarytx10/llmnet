package mcpserver

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// CallLog, if set, is where every tool call is appended (design rule 7). The
// daemon logs what reaches it; tools that only read local files never do.
var CallLog string

// logCalls records who called which tool and whether it failed. Arguments are
// left out: they can hold paths.
func logCalls(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		call, ok := req.(*mcp.CallToolRequest)
		if CallLog == "" || !ok {
			return res, err
		}
		e := struct {
			Time   time.Time `json:"time"`
			Client string    `json:"client,omitempty"` // as the client says
			Tool   string    `json:"tool"`
			Failed bool      `json:"failed,omitempty"`
		}{Time: time.Now().UTC(), Tool: bounded(call.Params.Name), Failed: err != nil}
		if r, ok := res.(*mcp.CallToolResult); ok && r != nil && r.IsError {
			e.Failed = true
		}
		if p := call.Session.InitializeParams(); p != nil && p.ClientInfo != nil {
			e.Client = bounded(p.ClientInfo.Name + " " + p.ClientInfo.Version)
		}
		if werr := appendLine(CallLog, e); werr != nil {
			log.Printf("call log: %v", werr) // stderr: stdout is the protocol
		}
		return res, err
	}
}

func bounded(s string) string {
	if len(s) > 100 {
		return s[:100]
	}
	return s
}

func appendLine(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(b, '\n'))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}
