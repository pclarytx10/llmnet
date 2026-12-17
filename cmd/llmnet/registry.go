package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/pclarytx10/llmnet/internal/catalog"
	"github.com/pclarytx10/llmnet/internal/daemonapi"
	"github.com/pclarytx10/llmnet/internal/installed"
	"github.com/pclarytx10/llmnet/internal/registry"
	"github.com/pclarytx10/llmnet/internal/store"
	"github.com/pclarytx10/llmnet/internal/trust"
)

const registryUsage = `usage:
  llmnet registry keygen <name>
  llmnet registry add [--file approved-models.json] [--by WHO] [--note WHY] [--until YYYY-MM-DD] <name | model-id>
  llmnet registry remove [--file approved-models.json] <model-id>
  llmnet registry sign --key <name.key> [--file approved-models.json] [--out registry.json] [--days 90]
  llmnet registry use [--key <name.pub>] <registry.json>
  llmnet registry show
  llmnet registry off`

const sourceFile = "approved-models.json"

// cmdRegistry keeps and applies the list of approved models. Like trust, it
// deliberately has no MCP tool.
func cmdRegistry(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New(registryUsage)
	}
	sub, args := args[0], args[1:]
	switch sub {
	case "keygen":
		return registryKeygen(args)
	case "add":
		return registryAdd(ctx, args)
	case "remove":
		return registryRemove(args)
	case "sign":
		return registrySign(args)
	case "use":
		return registryUse(args)
	case "show":
		return registryShow(ctx)
	case "off":
		return registryOff(args)
	}
	return errors.New(registryUsage)
}

func registryKeygen(args []string) error {
	if len(args) != 1 {
		return errors.New(registryUsage)
	}
	private, public, err := registry.NewKey()
	if err != nil {
		return err
	}
	if err := createFile(args[0]+".key", private, 0o600); err != nil {
		return err
	}
	if err := createFile(args[0]+".pub", public, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "wrote %s.key and %s.pub. The .key file isn't encrypted and can approve any model: keep it private and out of version control.\n", args[0], args[0])
	return nil
}

// createFile never overwrites: a lost key can't be made again.
func createFile(path string, b []byte, mode fs.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, werr := f.Write(b)
	return errors.Join(werr, f.Close())
}

func readSource(path string) (*registry.List, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &registry.List{Models: []registry.Model{}}, nil
	}
	if err != nil {
		return nil, err
	}
	l, err := registry.Parse(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return l, nil
}

func writeSource(path string, l *registry.List) error {
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if err := os.WriteFile(path+".tmp", b, 0o644); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func registryAdd(ctx context.Context, args []string) error {
	fl := flag.NewFlagSet("registry add", flag.ExitOnError)
	file := fl.String("file", sourceFile, "the list being edited")
	by := fl.String("by", "", "who approved it")
	note := fl.String("note", "", "why")
	until := fl.String("until", "", "last day it is approved, YYYY-MM-DD")
	fl.Parse(args)
	if fl.NArg() != 1 {
		return errors.New(registryUsage)
	}
	m := registry.Model{ModelID: fl.Arg(0), ApprovedBy: *by, Note: *note, ApprovedOn: time.Now().UTC().Truncate(time.Second)}
	if *until != "" {
		day, err := time.Parse(time.DateOnly, *until)
		if err != nil {
			return fmt.Errorf("--until: %w", err)
		}
		end := day.AddDate(0, 0, 1) // through the whole of that day, UTC
		m.Until = &end
	}
	name, id, detail, err := lookup(ctx, fl.Arg(0))
	switch {
	case err == nil:
		m.Name, m.ModelID = name, id
		fmt.Fprintln(os.Stderr, detail)
	case registry.IsModelID(m.ModelID):
		fmt.Fprintf(os.Stderr, "note: adding an ID the catalog couldn't describe (%v)\n", err)
	default:
		return err
	}
	l, err := readSource(*file)
	if err != nil {
		return err
	}
	if err := l.Add(m); err != nil {
		return err
	}
	if err := writeSource(*file, l); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "added %s to %s; sign it for this to take effect\n", m.ModelID, *file)
	return nil
}

// lookup describes a catalog model, so the approver sees what they approve.
func lookup(ctx context.Context, ref string) (name, id, detail string, err error) {
	c, err := catalog.Open()
	if err != nil {
		return "", "", "", err
	}
	snapshot, warning, err := c.Refresh(ctx)
	if err != nil {
		return "", "", "", err
	}
	if warning != "" {
		fmt.Fprintln(os.Stderr, "warning:", warning)
	}
	e, err := c.Find(snapshot, ref)
	if err != nil {
		return "", "", "", err
	}
	return e.Name, e.ModelID, fmt.Sprintf("%s at %s\n  license: %s\n  size:    %.1f MB in %d files\n  signer:  %s",
		e.Name, e.Revision, e.License, float64(e.SizeBytes)/1e6, e.Files, e.Signer), nil
}

func registryRemove(args []string) error {
	fl := flag.NewFlagSet("registry remove", flag.ExitOnError)
	file := fl.String("file", sourceFile, "the list being edited")
	fl.Parse(args)
	if fl.NArg() != 1 {
		return errors.New(registryUsage)
	}
	l, err := readSource(*file)
	if err != nil {
		return err
	}
	if !l.Remove(fl.Arg(0)) {
		return fmt.Errorf("that model is not in %s", *file)
	}
	if err := writeSource(*file, l); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "removed from %s; sign it and apply it on each machine for this to take effect\n", *file)
	return nil
}

func registrySign(args []string) error {
	fl := flag.NewFlagSet("registry sign", flag.ExitOnError)
	keyPath := fl.String("key", "", "private key from registry keygen")
	file := fl.String("file", sourceFile, "the list to sign")
	out := fl.String("out", registry.ListFile, "the signed list")
	days := fl.Int("days", 90, "how long the list is valid")
	fl.Parse(args)
	if fl.NArg() != 0 || *keyPath == "" || *days < 1 || *days > 3650 {
		return errors.New(registryUsage)
	}
	b, err := os.ReadFile(*keyPath)
	if err != nil {
		return err
	}
	key, err := registry.ParsePrivateKey(b)
	if err != nil {
		return fmt.Errorf("%s: %w", *keyPath, err)
	}
	if _, err := os.Stat(*file); err != nil {
		return err // an empty list revokes everything, so never make one up
	}
	l, err := readSource(*file)
	if err != nil {
		return err
	}
	l.Version++
	l.Issued = time.Now().UTC().Truncate(time.Second)
	l.Expires = l.Issued.AddDate(0, 0, *days)
	signed, err := registry.Sign(l, key)
	if err != nil {
		return err
	}
	if err := os.WriteFile(*out, signed, 0o644); err != nil {
		return err
	}
	if err := writeSource(*file, l); err != nil { // keep the new version
		return err
	}
	fmt.Fprintf(os.Stderr, "signed version %d with %d models into %s, valid until %s\n", l.Version, len(l.Models), *out, l.Expires.Format(time.DateOnly))
	return nil
}

func registryUse(args []string) error {
	fl := flag.NewFlagSet("registry use", flag.ExitOnError)
	keyPath := fl.String("key", "", "the registry's public key; needed the first time")
	fl.Parse(args)
	if fl.NArg() != 1 {
		return errors.New(registryUsage)
	}
	dir, err := trust.ConfigDir()
	if err != nil {
		return err
	}
	bundle, err := os.ReadFile(fl.Arg(0))
	if err != nil {
		return err
	}
	var key []byte
	if *keyPath != "" {
		if key, err = os.ReadFile(*keyPath); err != nil {
			return err
		}
		// Changing whose signature counts is a new decision.
		old, err := os.ReadFile(filepath.Join(dir, registry.KeyFile))
		if err == nil && string(old) != string(key) && !confirm("Replace the registry's signing key? [y/N] ") {
			return errors.New("not changed")
		}
	}
	l, err := registry.Use(dir, bundle, key)
	if err != nil {
		return asRoot(err)
	}
	fmt.Fprintf(os.Stderr, "using version %d: %d approved models, valid until %s\n", l.Version, len(l.Models), l.Expires.Format(time.DateOnly))
	if !time.Now().Before(l.Expires) {
		fmt.Fprintln(os.Stderr, "warning: this list has expired, so no model is approved")
	}
	return nil
}

func asRoot(err error) error {
	if errors.Is(err, fs.ErrPermission) && store.SystemInstalled() {
		return fmt.Errorf("changing the registry needs root: run it with sudo %s", daemonapi.SystemBinary)
	}
	return err
}

// registrySummary is the registry as trust show and registry show print it.
func registrySummary(r *registry.Installed) any {
	switch {
	case r == nil:
		return nil
	case r.Err != nil:
		return map[string]any{"error": r.Err.Error()}
	}
	return map[string]any{"version": r.List.Version, "issued": r.List.Issued, "expires": r.List.Expires,
		"expired": !time.Now().Before(r.List.Expires), "models": r.List.Models}
}

func registryShow(ctx context.Context) error {
	dir, err := trust.ConfigDir()
	if err != nil {
		return err
	}
	rules, err := trust.Load(dir)
	if err != nil {
		return err
	}
	list, err := installed.Source(daemonapi.ClientCLI).List(ctx)
	if err != nil {
		return err
	}
	type refused struct {
		ModelID string `json:"model_id"`
		Name    string `json:"name,omitempty"`
		Why     string `json:"why"`
	}
	not := []refused{}
	for _, r := range list {
		if err := rules.Allows(r.ModelID); err != nil {
			not = append(not, refused{r.ModelID, r.Name, err.Error()})
		}
	}
	return printJSON(map[string]any{"config_dir": dir, "registry": registrySummary(rules.Registry), "installed_but_refused": not})
}

func registryOff(args []string) error {
	if len(args) != 0 {
		return errors.New(registryUsage)
	}
	dir, err := trust.ConfigDir()
	if err != nil {
		return err
	}
	if !confirm("Stop requiring the registry's approval? Any model the policy allows could then be installed. [y/N] ") {
		return errors.New("not changed")
	}
	err = registry.Off(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return errors.New("no registry is set")
	}
	return asRoot(err)
}
