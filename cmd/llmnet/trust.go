package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/pclarytx10/llmnet/internal/daemonapi"
	"github.com/pclarytx10/llmnet/internal/store"
	"github.com/pclarytx10/llmnet/internal/trust"
)

const trustUsage = "usage: llmnet trust [show | block <model-id> | unblock <model-id> | add-witness <name> <hex-key> | remove-witness <name>]"

// cmdTrust shows and changes what may be installed. There is deliberately no
// MCP tool for it.
func cmdTrust(args []string) error {
	dir, err := trust.ConfigDir()
	if err != nil {
		return err
	}
	if len(args) == 0 || (len(args) == 1 && args[0] == "show") {
		r, err := trust.Load(dir)
		if err != nil {
			return err
		}
		witnesses := []trust.Witness{}
		for _, w := range r.Witnesses {
			witnesses = append(witnesses, trust.Witness{Name: w.Name, Key: fmt.Sprintf("%x", []byte(w.PublicKey))})
		}
		return printJSON(map[string]any{"config_dir": dir, "witnesses": witnesses, "blocked": r.Blocked,
			"min_tier": r.MinTier, "max_size_bytes": r.MaxBytes, "max_store_bytes": r.MaxStoreBytes, "max_download_bytes_per_s": r.MaxRate, "licenses": r.Licenses,
			"allow_unconfirmed_upstream": r.AllowUnconfirmed, "registry": registrySummary(r.Registry)})
	}
	l, err := trust.ReadLocal(dir)
	if err != nil {
		return err
	}
	switch {
	case args[0] == "block" && len(args) == 2:
		err = l.Block(args[1])
	case args[0] == "unblock" && len(args) == 2:
		if !l.Unblock(args[1]) {
			err = fmt.Errorf("that model is not blocked in trust.json")
		}
	case args[0] == "add-witness" && len(args) == 3:
		if err = l.AddWitness(args[1], args[2]); err == nil {
			// Trusting another key loosens what can be installed.
			fmt.Fprintf(os.Stderr, "Models signed by %s will count as mirror-attested.\n", args[1])
			if !confirm("Trust this witness? [y/N] ") {
				return fmt.Errorf("not added")
			}
		}
	case args[0] == "remove-witness" && len(args) == 2:
		if !l.RemoveWitness(args[1]) {
			err = fmt.Errorf("no witness of that name in trust.json (built-in ones can't be removed)")
		}
	default:
		return fmt.Errorf(trustUsage)
	}
	if err != nil {
		return err
	}
	err = l.Write(dir)
	if errors.Is(err, fs.ErrPermission) && store.SystemInstalled() {
		return fmt.Errorf("changing the trust list needs root: run it with sudo %s", daemonapi.SystemBinary)
	}
	return err
}
