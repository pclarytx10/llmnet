// Command llmnet is the daemon, the CLI and the MCP server.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pclarytx10/llmnet/internal/daemonapi"
	"github.com/pclarytx10/llmnet/internal/fetch"
	"github.com/pclarytx10/llmnet/internal/installed"
	"github.com/pclarytx10/llmnet/internal/mcpserver"
	"github.com/pclarytx10/llmnet/internal/modelid"
	"github.com/pclarytx10/llmnet/internal/netcheck"
	"github.com/pclarytx10/llmnet/internal/oms"
	"github.com/pclarytx10/llmnet/internal/openface"
	"github.com/pclarytx10/llmnet/internal/sandbox"
	"github.com/pclarytx10/llmnet/internal/store"
	"github.com/pclarytx10/llmnet/internal/trust"
	"github.com/pclarytx10/llmnet/internal/upstream"
)

// version is set by scripts/build.sh.
var version = "0.0.0-spike"

const usage = `llmnet: model installs that agents request and people approve

Usage:
  llmnet modelid <dir>
  llmnet verify --bundle model.sig --key key.pub <dir>
  llmnet verify-openface --manifest manifest.json [--witness name=hexkey]... <dir>
  llmnet verify --bundle model.sig --identity ID --issuer URL [--trusted-root root.json] <dir>
  llmnet install (--openface-manifest m.json | --bundle model.sig (--key key.pub | --identity ID --issuer URL)) [--yes] <quarantine-dir>
  llmnet attest (--openface-manifest m.json | --bundle model.sig (--key key.pub | --identity ID --issuer URL))
  llmnet trust [show | block ID | unblock ID | add-witness NAME KEY | remove-witness NAME]
  llmnet registry keygen NAME | add ID | remove ID | sign --key NAME.key
  llmnet registry use [--key NAME.pub] registry.json | show | off
  llmnet setup [--system]   write a service file, or print the higher-security setup script
  llmnet daemon [--system]  run the daemon
  llmnet migrate [--from DIR]   move a standard-mode store to higher security
  llmnet search [--format gguf] [--max-gb N] [--license ID] [--tag T] [--quant Q] [--max-params B] [--all] [words...]
  llmnet request <name | model-id>   ask the daemon to install a catalog model
  llmnet request --openface-manifest m.json [--torrent m.torrent]   ask the daemon to install
  llmnet approve <job-id> | deny <job-id>
  llmnet remove <model-id>   ask the daemon to remove an installed model
  llmnet cancel <job-id>   stop a waiting or downloading job
  llmnet jobs
  llmnet status            which security mode this is, and whether the daemon runs
  llmnet status [--wait] <job-id>
  llmnet list
  llmnet path [--verify] <model-id>
  llmnet fetch [--quarantine DIR] [--timeout 30m] [--no-netcheck] <magnet | file.torrent>
  llmnet netcheck [host...]   detect blocking or interception of hosts
  llmnet mcp [--allow-dir DIR]...
                        run the MCP server on stdio
  llmnet version
`

func main() {
	// The parser child: confine, check one file from stdin, exit.
	if len(os.Args) == 3 && os.Args[1] == sandbox.Arg {
		os.Exit(sandbox.Child(os.Args[2]))
	}
	store.Parse = sandbox.Check
	startMemProfile()
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	logCommand(os.Args[1])
	var err error
	switch os.Args[1] {
	case "modelid":
		err = cmdModelID(os.Args[2:])
	case "verify":
		err = cmdVerify(os.Args[2:])
	case "verify-openface":
		err = cmdVerifyOpenFace(os.Args[2:])
	case "install":
		err = cmdInstall(os.Args[2:])
	case "attest":
		err = cmdAttest(os.Args[2:])
	case "trust":
		err = cmdTrust(os.Args[2:])
	case "registry":
		err = cmdRegistry(ctx, os.Args[2:])
	case "setup":
		err = cmdSetup(os.Args[2:])
	case "daemon":
		err = cmdDaemon(ctx, os.Args[2:])
	case "migrate":
		err = cmdMigrate(ctx, os.Args[2:])
	case "search":
		err = cmdSearch(ctx, os.Args[2:])
	case "request":
		err = cmdRequest(ctx, os.Args[2:])
	case "approve":
		err = cmdApprove(ctx, os.Args[2:])
	case "deny":
		err = cmdDeny(ctx, os.Args[2:])
	case "remove":
		err = cmdRemove(ctx, os.Args[2:])
	case "cancel":
		err = cmdCancel(ctx, os.Args[2:])
	case "jobs":
		err = cmdJobs(ctx)
	case "status":
		err = cmdStatus(ctx, os.Args[2:])
	case "list":
		err = cmdList(ctx)
	case "path":
		err = cmdPath(ctx, os.Args[2:])
	case "fetch":
		err = cmdFetch(ctx, os.Args[2:])
	case "netcheck":
		err = cmdNetcheck(ctx, os.Args[2:])
	case "mcp":
		fs := flag.NewFlagSet("mcp", flag.ExitOnError)
		fs.Func("allow-dir", "a folder, besides the model store, that tools may read (repeatable)", func(v string) error {
			dir, err := filepath.Abs(v)
			mcpserver.AllowDirs = append(mcpserver.AllowDirs, dir)
			return err
		})
		fs.Parse(os.Args[2:])
		mcpserver.Version = version
		if root, err := store.UserRoot(); err == nil {
			mcpserver.CallLog = filepath.Join(root, "mcp-calls.jsonl")
		}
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
	spec := signerFlags(fs)
	fs.Parse(args)
	if fs.NArg() != 1 || *bundle == "" {
		return fmt.Errorf("usage: llmnet verify --bundle model.sig (--key key.pub | --identity ID --issuer URL) <dir>")
	}
	out, err := mcpserver.Verify(fs.Arg(0), *bundle, *spec)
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
	for _, s := range res.Sources {
		pct := 0.0
		if res.Size > 0 {
			pct = 100 * float64(s.Bytes) / float64(res.Size)
		}
		fmt.Fprintf(os.Stderr, "  %5.1f%%  %-7s %s\n", pct, s.Kind, s.Address)
	}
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

func openStore() (*store.Store, error) {
	root, err := store.DefaultRoot()
	if err != nil {
		return nil, err
	}
	return store.Open(root)
}

// cmdInstall verifies a quarantine directory against a signature, asks the
// person at the terminal to confirm, and installs it into the store.
func cmdInstall(args []string) error {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	ofManifest := fs.String("openface-manifest", "", "OpenFace manifest JSON (mirror-attested)")
	bundle := fs.String("bundle", "", "OMS signature bundle (publisher-signed)")
	spec := signerFlags(fs)
	var witnesses witnessFlags
	fs.Var(&witnesses, "witness", "trusted OpenFace witness as name=hexkey (repeatable); default: OpenFace's pinned keys")
	yes := fs.Bool("yes", false, "install without asking (for scripts run by a person)")
	unconfirmed := fs.Bool("allow-unconfirmed", false, "with a witness manifest: install even if Hugging Face can't be asked about the files")
	fs.Parse(args)
	if fs.NArg() != 1 || (*ofManifest == "") == (*bundle == "") {
		return fmt.Errorf("usage: llmnet install (--openface-manifest m.json | --bundle model.sig (--key key.pub | --identity ID --issuer URL)) [--yes] <quarantine-dir>")
	}
	dir := fs.Arg(0)
	onDisk, err := modelid.HashDir(dir, modelid.DefaultIgnore)
	if err != nil {
		return err
	}

	r, err := signedReceipt(*ofManifest, *bundle, *spec, witnesses)
	if err != nil {
		return err
	}
	if err := oms.CheckFiles(r.Files, onDisk); err != nil {
		return fmt.Errorf("not installed: files do not match the signature: %w", err)
	}
	if err := store.CheckFormats(r.Files); err != nil {
		return err
	}
	upstreamNote := ""
	if r.Tier == "mirror_attested" {
		switch err := (upstream.Client{}).Check(context.Background(), r.Name, r.Revision, r.Files); {
		case err == nil:
			upstreamNote = " (file hashes confirmed by Hugging Face)"
		case errors.Is(err, upstream.ErrUnavailable) && *unconfirmed:
			upstreamNote = " (NOT confirmed: " + err.Error() + ")"
		case errors.Is(err, upstream.ErrUnavailable):
			return fmt.Errorf("not installed: %w (--allow-unconfirmed installs on the witness's word alone)", err)
		default:
			return fmt.Errorf("not installed: %w", err)
		}
	}

	config, err := trust.ConfigDir()
	if err != nil {
		return err
	}
	rules, err := trust.Load(config)
	if err != nil {
		return err
	}
	if err := rules.Allows(r.ModelID); err != nil {
		return fmt.Errorf("not installed: %w", err)
	}

	var size int64
	for _, f := range onDisk {
		size += f.Size
	}
	name := r.Name
	if name == "" {
		name = "(unnamed)"
	}
	fmt.Fprintf(os.Stderr, "Install %s\n  tier:     %s\n  signer:   %s\n", name, r.Tier, r.Signer)
	if r.Upstream != "" {
		fmt.Fprintf(os.Stderr, "  upstream: %s%s\n", r.Upstream, upstreamNote)
	}
	if r.License != "" {
		fmt.Fprintf(os.Stderr, "  license:  %s\n", r.License)
	}
	fmt.Fprintf(os.Stderr, "  size:     %.1f MB in %d files\n  model ID: %s\n", float64(size)/1e6, len(r.Files), r.ModelID)
	if r.Tier == "mirror_attested" {
		fmt.Fprintln(os.Stderr, "  note:     a witness checked these files match the upstream commit; the publisher did not sign them")
	}
	if !*yes && !confirm("Install? [y/N] ") {
		return fmt.Errorf("not installed: not confirmed (use --yes only if a person approved this)")
	}

	s, err := openStore()
	if err != nil {
		return err
	}
	path, err := s.Install(dir, r)
	tier := r.Tier
	if errors.Is(err, store.ErrAlreadyInstalled) {
		// Same files are already installed: record this signature, and
		// move the model up a tier if it is stronger. No new download.
		rec, aerr := s.AddSignature(r)
		switch {
		case aerr == nil:
			fmt.Fprintf(os.Stderr, "already installed; upgraded to %s without a new download\n", rec.Tier)
		case errors.Is(aerr, store.ErrNotUpgraded):
			fmt.Fprintf(os.Stderr, "already installed as %s; signature recorded\n", rec.Tier)
		default:
			return aerr
		}
		tier = rec.Tier
	} else if err != nil {
		return err
	}
	return printJSON(map[string]string{"model_id": r.ModelID, "path": path, "tier": tier})
}

// confirm asks on the controlling terminal, never stdin, so a pipe or an
// agent writing to stdin can't answer for the person.
func confirm(prompt string) bool {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, "no terminal to ask for confirmation")
		return false
	}
	defer tty.Close()
	fmt.Fprint(tty, prompt)
	var answer string
	fmt.Fscanln(tty, &answer)
	a := strings.ToLower(strings.TrimSpace(answer))
	return a == "y" || a == "yes"
}

func cmdList(ctx context.Context) error {
	list, err := installed.Source(daemonapi.ClientCLI).List(ctx)
	if err != nil {
		return err
	}
	type row struct {
		ModelID   string `json:"model_id"`
		Name      string `json:"name,omitempty"`
		Tier      string `json:"tier"`
		Signer    string `json:"signer"`
		SizeBytes int64  `json:"size_bytes"`
	}
	rows := []row{}
	for _, r := range list {
		rows = append(rows, row{r.ModelID, r.Name, r.Tier, r.Signer, r.SizeBytes})
	}
	return printJSON(rows)
}

func cmdPath(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("path", flag.ExitOnError)
	verify := fs.Bool("verify", false, "re-hash the installed files against the receipt")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: llmnet path [--verify] <model-id>")
	}
	p, r, err := installed.Source(daemonapi.ClientCLI).Path(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	if *verify {
		if err := store.VerifyDir(p, r); err != nil {
			return fmt.Errorf("installed files changed: %w", err)
		}
		fmt.Fprintln(os.Stderr, "verified")
	}
	fmt.Println(p)
	return nil
}

// signedReceipt verifies an OpenFace manifest or an OMS bundle and returns
// the signed file list and signer as a receipt.
func signedReceipt(ofManifest, bundle string, spec mcpserver.SignerSpec, witnesses witnessFlags) (store.Receipt, error) {
	var r store.Receipt
	if ofManifest != "" {
		raw, err := os.ReadFile(ofManifest)
		if err != nil {
			return r, err
		}
		m, err := openface.Parse(raw)
		if err != nil {
			return r, err
		}
		trusted := []openface.Witness(witnesses)
		if len(trusted) == 0 {
			trusted = openface.DefaultWitnesses
		}
		a, err := openface.Verify(m, trusted, modelid.DefaultIgnore)
		if err != nil {
			return r, fmt.Errorf("not installed: %w", err)
		}
		r = store.Receipt{ModelID: a.ModelID, Tier: a.Tier, Source: "openface", Name: a.RepoID,
			Revision: a.Revision, Upstream: a.Upstream, Signer: "witness " + a.Witness, License: a.License, Files: a.Files}
	} else {
		accept, err := spec.Trust()
		if err != nil {
			return r, err
		}
		b, err := os.ReadFile(bundle)
		if err != nil {
			return r, err
		}
		st, signer, err := oms.VerifyBundle(b, accept)
		if err != nil {
			return r, fmt.Errorf("not installed: %w", err)
		}
		files, err := st.Files()
		if err != nil {
			return r, fmt.Errorf("not installed: %w", err)
		}
		id, err := modelid.ID(files)
		if err != nil {
			return r, err
		}
		r = store.Receipt{ModelID: id, Tier: "publisher_signed", Source: "oms", Signer: signer, Files: files}
	}
	return r, nil
}

// cmdAttest adds a signature to an installed model, checking it against
// the installed files. A stronger tier upgrades the model with no download.
func cmdAttest(args []string) error {
	fs := flag.NewFlagSet("attest", flag.ExitOnError)
	ofManifest := fs.String("openface-manifest", "", "OpenFace manifest JSON")
	bundle := fs.String("bundle", "", "OMS signature bundle")
	spec := signerFlags(fs)
	var witnesses witnessFlags
	fs.Var(&witnesses, "witness", "trusted OpenFace witness as name=hexkey (repeatable)")
	fs.Parse(args)
	if fs.NArg() != 0 || (*ofManifest == "") == (*bundle == "") {
		return fmt.Errorf("usage: llmnet attest (--openface-manifest m.json | --bundle model.sig (--key key.pub | --identity ID --issuer URL))")
	}
	r, err := signedReceipt(*ofManifest, *bundle, *spec, witnesses)
	if err != nil {
		return err
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	rec, err := s.AddSignature(r)
	switch {
	case errors.Is(err, store.ErrNotUpgraded):
		fmt.Fprintf(os.Stderr, "signature recorded; model stays %s\n", rec.Tier)
	case err != nil:
		return err
	default:
		fmt.Fprintf(os.Stderr, "upgraded to %s without a new download\n", rec.Tier)
	}
	return printJSON(map[string]any{"model_id": rec.ModelID, "tier": rec.Tier, "signatures": rec.Signatures})
}

// signerFlags registers the flags that say which publisher signature to
// accept: a key, or a keyless (Sigstore) identity.
func signerFlags(fs *flag.FlagSet) *mcpserver.SignerSpec {
	s := &mcpserver.SignerSpec{}
	fs.StringVar(&s.KeyPath, "key", "", "publisher public key (PEM), for key-signed bundles")
	fs.StringVar(&s.Identity.Subject, "identity", "", "keyless: the signer's exact identity (email or CI workflow URI)")
	fs.StringVar(&s.Identity.SubjectRegex, "identity-regex", "", "keyless: regular expression the whole identity must match")
	fs.StringVar(&s.Identity.Issuer, "issuer", "", "keyless: exact OIDC issuer, e.g. https://token.actions.githubusercontent.com")
	fs.StringVar(&s.Identity.IssuerRegex, "issuer-regex", "", "keyless: regular expression the whole issuer must match")
	fs.StringVar(&s.TrustedRootPath, "trusted-root", "", "keyless: trusted_root.json to use offline (default: fetch Sigstore's public-good root)")
	return s
}
