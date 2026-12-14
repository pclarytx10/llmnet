package sandbox

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// sandbox-exec applies the profile before the child starts. It is marked
// deprecated by Apple but has no replacement for command-line programs.
func command(ctx context.Context, exe, ext string) (*exec.Cmd, error) {
	if strings.ContainsAny(exe, "\"\\\n") {
		return nil, fmt.Errorf("can't sandbox a binary at %q", exe)
	}
	// Later rules win: no home directories or temporary files, except the
	// binary itself.
	profile := `(version 1)
(allow default)
(deny network*)
(deny file-write*)
(deny process-fork)
(deny mach-lookup)
(deny file-read-data (subpath "/Users") (subpath "/private/etc") (subpath "/private/var") (subpath "/private/tmp") (subpath "/Volumes"))
(allow file-read* (literal "` + exe + `"))
`
	return exec.CommandContext(ctx, "/usr/bin/sandbox-exec", "-p", profile, exe, Arg, ext), nil
}

func confine() error { return nil }
