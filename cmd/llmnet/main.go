// Command llmnet is the Phase 0 spike CLI.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pclarytx10/llmnet/internal/fetch"
	"github.com/pclarytx10/llmnet/internal/mcpserver"
	"github.com/pclarytx10/llmnet/internal/modelid"
	"github.com/pclarytx10/llmnet/internal/netcheck"
	"github.com/pclarytx10/llmnet/internal/openface"
)

const version = "0.0.0-spike"

const usage = `llmnet (Phase 0 spike)

Usage:
  llmnet modelid <dir>
  llmnet verify --bundle model.sig --key key.pub <dir>
  llmnet verify-openface --manifest manifest.json [--witness name=hexkey]... <dir>
  llmnet fetch [--quarantine DIR] [--timeout 30m] [--no-netcheck] <magnet | file.torrent>
  llmnet netcheck [host...]   detect blocking or interception of hosts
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
	case "verify-openface":
		err = cmdVerifyOpenFace(os.Args[2:])
	case "fetch":
		err = cmdFetch(ctx, os.Args[2:])
	case "netcheck":
		err = cmdNetcheck(ctx, os.Args[2:])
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
	noCheck := fs.Bool("no-netcheck", false, "skip the check for blocked web seeds")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: llmnet fetch [--quarantine DIR] <magnet | file.torrent>")
	}
	src := fs.Arg(0)
	isMagnet := strings.HasPrefix(src, "magnet:")
	if !*noCheck {
		var hosts []string
		if isMagnet {
			hosts = netcheck.MagnetWebSeedHosts(src)
		} else if h, err := fetch.WebSeedHosts(src); err == nil {
			hosts = h
		}
		if len(hosts) > 0 {
			warnBlocked(netcheck.CheckAll(ctx, hosts, netcheck.Options{}), "web seed")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	fo := fetch.Options{
		Quarantine: *q,
		NoUpload:   true,
		Progress: func(done, total int64) {
			fmt.Fprintf(os.Stderr, "\r%d / %d bytes", done, total)
		},
	}
	var res *fetch.Result
	var err error
	if isMagnet {
		res, err = fetch.Magnet(ctx, src, fo)
	} else {
		res, err = fetch.TorrentFile(ctx, src, fo)
	}
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "downloaded into quarantine; verify before use")
	return printJSON(res)
}

// warnBlocked prints a notice for every blocked host and reports whether
// any were blocked.
func warnBlocked(results []netcheck.Result, role string) bool {
	blocked := false
	for _, r := range results {
		if !r.Status.Blocked() {
			continue
		}
		blocked = true
		fmt.Fprintf(os.Stderr, "warning: %s %s is %s: %s\n", role, r.Host, r.Status, r.Detail)
		if r.Hint != "" {
			fmt.Fprintf(os.Stderr, "         %s\n", r.Hint)
		}
	}
	if blocked && role == "web seed" {
		fmt.Fprintln(os.Stderr, "         Continuing with BitTorrent peers; the download may be slow or stall if the swarm is thin.")
	}
	return blocked
}

func cmdNetcheck(ctx context.Context, args []string) error {
	hosts := args
	if len(hosts) == 0 {
		hosts = netcheck.DefaultHosts
	}
	results := netcheck.CheckAll(ctx, hosts, netcheck.Options{})
	blocked := warnBlocked(results, "host")
	if err := printJSON(results); err != nil {
		return err
	}
	if blocked {
		os.Exit(4)
	}
	return nil
}

type witnessFlags []openface.Witness

func (w *witnessFlags) String() string { return fmt.Sprint(len(*w), " witnesses") }
func (w *witnessFlags) Set(v string) error {
	name, key, ok := strings.Cut(v, "=")
	if !ok || name == "" {
		return fmt.Errorf("want name=hexkey, got %q", v)
	}
	k, err := openface.ParseKey(key)
	if err != nil {
		return err
	}
	*w = append(*w, openface.Witness{Name: name, PublicKey: k})
	return nil
}

func cmdVerifyOpenFace(args []string) error {
	fs := flag.NewFlagSet("verify-openface", flag.ExitOnError)
	manifest := fs.String("manifest", "", "OpenFace manifest JSON (bare or as the catalog API returns it)")
	var witnesses witnessFlags
	fs.Var(&witnesses, "witness", "trusted witness as name=hexkey (repeatable); default: OpenFace's two pinned witness keys")
	fs.Parse(args)
	if fs.NArg() != 1 || *manifest == "" {
		return fmt.Errorf("usage: llmnet verify-openface --manifest manifest.json [--witness name=hexkey]... <dir>")
	}
	trusted := []openface.Witness(witnesses)
	if len(trusted) == 0 {
		trusted = openface.DefaultWitnesses
		fmt.Fprintln(os.Stderr, "note: trusting OpenFace's pinned witness keys (openface-epyc-datasets, openface-witness-1)")
	}
	out, err := mcpserver.VerifyOpenFace(fs.Arg(0), *manifest, trusted)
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
