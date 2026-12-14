// Package sandbox parses model files in a child process that has no network
// and can't open or change files, so that a bug in a parser gives an
// attacker nothing to work with. The child gets the file already open, as
// its standard input.
//
// If the child can't be confined, the check fails.
package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pclarytx10/llmnet/internal/store"
)

// Arg is the hidden first argument that makes llmnet act as the child. A
// program using Check must call Child when it sees it.
const Arg = "__llmnet-check"

const (
	timeout = 2 * time.Minute
	refused = 3 // the child's exit status for a file that fails the check
	probe   = "probe"
)

// Check is store.CheckHeader, run in a confined child.
func Check(path string) error {
	if !store.Checked(path) {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	out, err := run(strings.ToLower(filepath.Ext(path)), f)
	if err != nil {
		return err
	}
	if out != "" {
		return errors.New(out)
	}
	return nil
}

// run starts a child on in. It returns why the file was refused, or an error
// when the check itself couldn't be done.
func run(ext string, in *os.File) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd, err := command(ctx, exe, ext)
	if err != nil {
		return "", err
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, &stdout, &stderr
	cmd.Env = []string{"GOTRACEBACK=none"}
	err = cmd.Run()
	var exit interface{ ExitCode() int }
	switch {
	case err == nil:
		return "", nil
	case ctx.Err() != nil:
		return "", errors.New("checking the file took too long")
	case errors.As(err, &exit) && exit.ExitCode() == refused:
		return clip(stdout.String()), nil
	}
	return "", fmt.Errorf("sandboxed check failed: %w: %s", err, clip(stderr.String()))
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 500 {
		s = s[:500]
	}
	return s
}

// Child confines this process, checks standard input as a file of type ext,
// and returns the exit status.
func Child(ext string) int {
	if err := confine(); err != nil {
		fmt.Fprintln(os.Stderr, "can't confine the parser:", err)
		return 1
	}
	var err error
	if ext == probe {
		err = escapes()
	} else {
		err = store.CheckFile(ext, os.Stdin)
	}
	if err != nil {
		fmt.Println(err)
		return refused
	}
	return 0
}

// escapes reports anything the confinement should have stopped, for tests.
func escapes() error {
	var got []string
	if f, err := os.Open("/etc/hosts"); err == nil {
		f.Close()
		if _, err := os.ReadFile("/etc/hosts"); err == nil {
			got = append(got, "read a file")
		}
	}
	if f, err := os.CreateTemp("/tmp", "llmnet-escape"); err == nil {
		f.Close()
		os.Remove(f.Name())
		got = append(got, "created a file")
	}
	if l, err := net.Listen("tcp", "127.0.0.1:0"); err == nil {
		l.Close()
		got = append(got, "opened a socket")
	}
	if got != nil {
		return errors.New(strings.Join(got, ", "))
	}
	return nil
}
