//go:build !darwin && !(linux && (amd64 || arm64))

package sandbox

import (
	"context"
	"errors"
	"os/exec"
)

var errUnsupported = errors.New("no parser sandbox on this platform")

func command(context.Context, string, string) (*exec.Cmd, error) { return nil, errUnsupported }

func confine() error { return errUnsupported }
