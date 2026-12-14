// Package window asks the person at the desktop about an install request: a
// notification, then a window with the request's details (design decision D2,
// standard mode).
//
// It is only a way to answer from outside MCP. A program running as the user
// could click the button, which is standard mode's documented limit, so
// higher-security mode never uses it.
package window

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/pclarytx10/llmnet/internal/daemon"
)

// Supported reports whether there is a window to ask in. macOS only so far.
const Supported = runtime.GOOS == "darwin"

// The text reaches the scripts as arguments, never as part of their source.
//
// The default button is Later: the window comes to the front by itself, and a
// Return typed into whatever the person was doing must not approve anything.
const (
	notifyScript = `on run argv
	display notification (item 1 of argv) with title (item 2 of argv)
end run`
	dialogScript = `on run argv
	activate
	set r to display dialog (item 1 of argv) with title (item 2 of argv) buttons {"Deny", "Later", "Approve"} default button "Later" with icon caution giving up after (item 3 of argv as integer)
	if gave up of r then return "Later"
	return button returned of r
end run`
)

// run runs one AppleScript, and is a variable so that tests show nothing.
var run = func(ctx context.Context, script string, args ...string) (string, error) {
	// A full path, so that $PATH can't choose what answers.
	cmd := exec.CommandContext(ctx, "/usr/bin/osascript", append([]string{"-e", script}, args...)...)
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		err = fmt.Errorf("osascript: %s", strings.TrimSpace(string(exit.Stderr)))
	}
	return strings.TrimSpace(string(out)), err
}

// Ask shows job j and waits for an answer, until ctx ends or the request
// expires. Anything but a press of Approve or Deny is "later".
func Ask(ctx context.Context, j daemon.Job) (daemon.Answer, error) {
	seconds := int(time.Until(j.Expires).Seconds())
	if seconds < 1 {
		return daemon.AnswerLater, nil
	}
	// The window matters; a notification that can't be shown does not.
	title := "llmnet: approve a model install?"
	if j.Kind == daemon.KindRemove {
		title = "llmnet: approve removing a model?"
	}
	run(ctx, notifyScript, fmt.Sprintf("%s is waiting for approval, code %s", j.Name, j.Code), "llmnet")
	out, err := run(ctx, dialogScript, text(j), title, strconv.Itoa(seconds))
	if err != nil {
		return daemon.AnswerLater, err
	}
	switch out {
	case "Approve":
		return daemon.AnswerApprove, nil
	case "Deny":
		return daemon.AnswerDeny, nil
	}
	return daemon.AnswerLater, nil
}

// text is what the window says. Every value comes from the verified job, whose
// names are limited to the characters repo names use.
func text(j daemon.Job) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("Code %s", j.Code)
	line("")
	if j.Local {
		line("The files are ones already on this computer, checked against the signature.")
		line("")
	}
	if j.Kind == daemon.KindRemove {
		line("REMOVE this model from the store. Its files are deleted.")
		line("")
		line("Model: %s", j.Name)
		line("Size: %.1f MB in %d files", float64(j.SizeBytes)/1e6, j.FileCount)
		line("Model ID: %s", j.ModelID)
		return b.String()
	}
	line("Model: %s", j.Name)
	switch j.Tier {
	case "mirror_attested":
		line("Trust: a witness checked these files match the upstream commit. The publisher did NOT sign them.")
	default:
		line("Trust: %s", j.Tier)
	}
	line("Signer: %s", j.Signer)
	if j.Upstream != "" {
		line("Upstream: %s", j.UpstreamLine())
	}
	if j.License != "" {
		line("License: %s", j.License)
		if strings.HasPrefix(j.License, "llama") || j.License == "gemma" {
			line("This license has conditions on use and sharing; read it before approving.")
		}
	}
	line("Size: %.1f MB in %d files", float64(j.SizeBytes)/1e6, j.FileCount)
	line("Model ID: %s", j.ModelID)
	line("")
	line("Standard mode: this stops an agent that can only use llmnet's tools, not one that can run programs as you.")
	return b.String()
}
