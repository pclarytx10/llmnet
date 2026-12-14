package mcpserver

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pclarytx10/llmnet/internal/modelid"
	"github.com/pclarytx10/llmnet/internal/netcheck"
)

// Everything a tool returns reaches an agent that may act on what it reads, so
// text chosen by someone else (a publisher's file names, a certificate, a
// block page's redirect) is checked here or left out.

const unusualName = "a file name has unexpected characters; llmnet won't repeat it"

var errUnreadableDir = errors.New("the directory can't be hashed: it is missing or unreadable, or holds a symlink or special file")

// plainFiles returns files with any unusual name replaced by its digest.
func plainFiles(files []modelid.File) []modelid.File {
	out := make([]modelid.File, len(files))
	for i, f := range files {
		if !modelid.PlainPath(f.Path) {
			f.Path = "unusual-name-" + f.SHA256[:min(12, len(f.SHA256))]
		}
		out[i] = f
	}
	return out
}

// name returns s if it looks like a repo name, revision or license ID, else
// nothing.
func name(s string) string {
	if !modelid.PlainPath(s) {
		return ""
	}
	return s
}

// plainNetwork keeps what netcheck itself concluded and drops what came from
// the network: certificate names, error text and the redirect's path.
func plainNetwork(r netcheck.Result) netcheck.Result {
	out := netcheck.Result{Host: name(r.Host), Status: r.Status, Hint: r.Hint, Addresses: r.Addresses}
	if u, err := url.Parse(r.BlockPage); err == nil && r.BlockPage != "" && modelid.PlainPath(u.Hostname()) {
		out.BlockPage = u.Scheme + "://" + u.Hostname()
	}
	return out
}

// fenceErrors bounds every failed tool call's message and strips what could
// disguise it.
func fenceErrors(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		if r, ok := res.(*mcp.CallToolResult); ok && r != nil && r.IsError {
			for _, c := range r.Content {
				if t, ok := c.(*mcp.TextContent); ok {
					t.Text = strings.TrimSpace(fence(t.Text))
				}
			}
		}
		return res, err
	}
}
