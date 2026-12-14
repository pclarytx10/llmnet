package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/pclarytx10/llmnet/internal/daemonapi"
	"github.com/pclarytx10/llmnet/internal/service"
)

// cmdSetup writes the standard-mode service file, or prints the script that
// sets up higher-security mode. It never runs anything as root.
func cmdSetup(args []string) error {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	system := fs.Bool("system", false, "print the script for higher-security mode")
	fs.Parse(args)
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	if *system {
		f, err := os.Open(exe)
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return err
		}
		script, err := service.System(runtime.GOOS, exe, hex.EncodeToString(h.Sum(nil)))
		if err != nil {
			return err
		}
		fmt.Print(script)
		fmt.Fprintln(os.Stderr, "Nothing has changed. Save this, read it and run it with sudo:\n  llmnet setup --system > setup.sh && sudo sh setup.sh")
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path, content, enable, err := service.User(runtime.GOOS, home, exe)
	if err != nil {
		return err
	}
	path = filepath.Join(home, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s\nTo start the daemon now and at login:\n  %s\n", path, enable)
	fmt.Printf("\n%s\nFor the stronger setup, see `llmnet setup --system`.\n", daemonapi.CurrentMode().Sentence())
	return nil
}
