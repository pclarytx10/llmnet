// Package service writes the files that keep the daemon running: a user
// service in standard mode, and a root setup script for higher-security mode.
package service

import (
	"encoding/xml"
	"fmt"
	"strings"
)

// Label names the service on macOS.
const Label = "org.llmnet.daemon"

// User returns the standard-mode service file for goos, running binary: its
// path under home and the command that turns it on.
func User(goos, home, binary string) (path, content, enable string, err error) {
	if strings.ContainsAny(binary, "\n\r\"\\%$") {
		return "", "", "", fmt.Errorf("the binary's path %q has characters a service file can't hold", binary)
	}
	switch goos {
	case "darwin":
		path = "Library/LaunchAgents/" + Label + ".plist"
		// launchd discards a job's messages unless it is told where to put them.
		return path, plist(binary, "", home+"/Library/Logs/llmnet.log", "daemon"), `launchctl bootstrap gui/$(id -u) "$HOME/` + path + `"`, nil
	case "linux":
		path = ".config/systemd/user/llmnet.service"
		return path, `[Unit]
Description=llmnet daemon

[Service]
ExecStart="` + binary + `" daemon
Restart=on-failure

[Install]
WantedBy=default.target
`, "systemctl --user daemon-reload && systemctl --user enable --now llmnet", nil
	}
	return "", "", "", fmt.Errorf("no service file for %s", goos)
}

// plist is a launchd job; user is empty for a LaunchAgent.
func plist(binary, user, log string, args ...string) string {
	esc := func(s string) string {
		var b strings.Builder
		xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	out := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>` + Label + `</string>
	<key>ProgramArguments</key>
	<array>
`
	for _, a := range append([]string{binary}, args...) {
		out += "\t\t<string>" + esc(a) + "</string>\n"
	}
	out += "\t</array>\n"
	if user != "" {
		out += "\t<key>UserName</key><string>" + esc(user) + "</string>\n\t<key>GroupName</key><string>" + esc(user) + "</string>\n"
	}
	out += "\t<key>StandardErrorPath</key><string>" + esc(log) + "</string>\n"
	return out + `	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><true/>
</dict>
</plist>
`
}
