// Command llmnet is the Phase 0 spike CLI.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pclarytx10/llmnet/internal/fetch"
	"github.com/pclarytx10/llmnet/internal/mcpserver"
	"github.com/pclarytx10/llmnet/internal/modelid"
)

const version = "0.0.0-spike"

const usage = `llmnet (Phase 0 spike)

Usage:
  llmnet modelid <dir>
  llmnet verify --bundle model.sig --key key.pub <dir>
  llmnet fetch [--quarantine DIR] [--timeout 30m] <magnet>
  llmnet mcp            run the MCP server on stdio
  llmnet version
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var err error
	switch os.Args[1] {
	case "modelid":
		err = cmdModelID(os.Args[2:])
	case "verify":
		err = cmdVerify(os.Args[2:])
	case "fetch":
		err = cmdFetch(ctx, os.Args[2:])
	case "mcp":
		mcpserver.Version = version
		err = mcpserver.New().Run(ctx, &mcp.StdioTransport{})
	case "version":
		fmt.Println(version)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func cmdModelID(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: llmnet modelid <dir>")
	}
	files, err := modelid.HashDir(args[0], modelid.DefaultIgnore)
	if err != nil {
		return err
	}
	id, err := modelid.ID(files)
	if err != nil {
		return err
	}
	return printJSON(map[string]any{"model_id": id, "files": files})
}

func cmdVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	bundle := fs.String("bundle", "", "OMS signature bundle")
	key := fs.String("key", "", "publisher public key (PEM)")
	fs.Parse(args)
	if fs.NArg() != 1 || *bundle == "" || *key == "" {
		return fmt.Errorf("usage: llmnet verify --bundle model.sig --key key.pub <dir>")
	}
	out, err := mcpserver.Verify(fs.Arg(0), *bundle, *key)
	if err != nil {
		return err
	}
	if err := printJSON(out); err != nil {
		return err
	}
	if !out.Verified {
		os.Exit(3)
	}
	return nil
}

func cmdFetch(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("fetch", flag.ExitOnError)
	q := fs.String("quarantine", "quarantine", "download directory")
	timeout := fs.Duration("timeout", 30*time.Minute, "give up after this long")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: llmnet fetch [--quarantine DIR] <magnet>")
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	res, err := fetch.Magnet(ctx, fs.Arg(0), fetch.Options{
		Quarantine: *q,
		NoUpload:   true,
		Progress: func(done, total int64) {
			fmt.Fprintf(os.Stderr, "\r%d / %d bytes", done, total)
		},
	})
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "downloaded into quarantine; verify before use")
	return printJSON(res)
}
