package service

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/pclarytx10/llmnet/internal/authz"
	"github.com/pclarytx10/llmnet/internal/daemonapi"
	"github.com/pclarytx10/llmnet/internal/store"
)

var safePath = regexp.MustCompile(`^/[A-Za-z0-9._ /-]+$`)

// System returns the shell script that sets up higher-security mode on goos.
// It installs the binary at source, which must still hash to sha256 when the
// script runs. A person reads it and runs it with sudo; llmnet never does.
func System(goos, source, sha256 string) (string, error) {
	if !safePath.MatchString(source) || strings.Trim(sha256, "0123456789abcdef") != "" || len(sha256) != 64 {
		return "", fmt.Errorf("can't put %q in a setup script; copy the binary to a plainer path", source)
	}
	var user, service, remove string
	switch goos {
	case "linux":
		user = `id llmnet >/dev/null 2>&1 || useradd --system --user-group --no-create-home --home-dir ` + store.SystemRoot + ` --shell /usr/sbin/nologin llmnet
`
		service = `cat > /etc/systemd/system/llmnet.service <<'UNIT'
[Unit]
Description=llmnet daemon (higher-security mode)
After=network-online.target
Wants=network-online.target

[Service]
User=llmnet
Group=llmnet
ExecStart=` + daemonapi.SystemBinary + ` daemon --system
Restart=on-failure
RuntimeDirectory=llmnet
RuntimeDirectoryMode=0755
UMask=0022
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ReadWritePaths=` + store.SystemRoot + `

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
systemctl enable llmnet
systemctl restart llmnet
`
		remove = "systemctl disable --now llmnet; rm /etc/systemd/system/llmnet.service"
	case "darwin":
		user = `if ! id llmnet >/dev/null 2>&1; then
	n=300
	while dscl . -list /Users UniqueID | awk '{print $2}' | grep -qx "$n" || dscl . -list /Groups PrimaryGroupID | awk '{print $2}' | grep -qx "$n"; do
		n=$((n + 1))
	done
	dscl . -create /Groups/llmnet
	dscl . -create /Groups/llmnet PrimaryGroupID "$n"
	dscl . -create /Users/llmnet
	dscl . -create /Users/llmnet UniqueID "$n"
	dscl . -create /Users/llmnet PrimaryGroupID "$n"
	dscl . -create /Users/llmnet UserShell /usr/bin/false
	dscl . -create /Users/llmnet NFSHomeDirectory ` + store.SystemRoot + `
	dscl . -create /Users/llmnet IsHidden 1
fi
`
		file := "/Library/LaunchDaemons/" + Label + ".plist"
		service = `cat > ` + file + ` <<'PLIST'
` + plist(daemonapi.SystemBinary, "llmnet", store.SystemRoot+"/daemon.log", "daemon", "--system") + `PLIST
chown root:wheel ` + file + `
chmod 644 ` + file + `
# Approving in the macOS dialog needs this right. Writing it here, as root,
# stops anyone else from defining it first.
security authorizationdb write ` + authz.Right + ` <<'PLIST'
` + authz.RightPlist + `PLIST
launchctl bootout system/` + Label + ` 2>/dev/null || true
launchctl bootstrap system ` + file + `
`
		remove = "launchctl bootout system/" + Label + "; rm /Library/LaunchDaemons/" + Label + ".plist; security authorizationdb remove " + authz.Right
	default:
		return "", fmt.Errorf("no setup script for %s", goos)
	}
	bin := daemonapi.SystemBinary
	approve := "approve installs with: sudo -k " + bin + " approve <job>"
	if goos == "darwin" {
		approve = "approve installs with: " + bin + " approve <job> (over SSH, with sudo -k)"
	}
	dir := strings.TrimSuffix(bin, "/llmnet")
	check := "sha256sum"
	if goos == "darwin" {
		check = "shasum -a 256"
	}
	return `#!/bin/sh
# Sets up llmnet's higher-security mode: a separate llmnet user owns the store,
# trust list and policy, and approving an install needs a person: sudo, or
# on macOS the system's authentication dialog.
# Read this, then run it with sudo. To undo it, as root:
#   ` + remove + `; rm -r ` + store.SystemConfig + ` ` + dir + `
# then remove ` + store.SystemRoot + ` and the llmnet user if you no longer want the models.
set -eu
[ "$(id -u)" = 0 ] || { echo "run this with sudo" >&2; exit 1; }
umask 022

# Nobody but root may be able to swap the binary that sudo runs.
mkdir -p ` + dir + `
for d in /usr/local /usr/local/libexec ` + dir + `; do
	[ -z "$(find "$d" -maxdepth 0 \( ! -user root -o -perm -020 -o -perm -002 \))" ] ||
		{ echo "$d is writable by others than root; fix that first" >&2; exit 1; }
done

` + user + `
mkdir -p ` + dir + ` ` + store.SystemConfig + ` ` + store.SystemRoot + `
install -m 755 '` + source + `' ` + bin + `.new
echo '` + sha256 + `  ` + bin + `.new' | ` + check + ` -c - >/dev/null || { rm ` + bin + `.new; echo "the binary changed since this script was made" >&2; exit 1; }
mv ` + bin + `.new ` + bin + `
chown -R llmnet:llmnet ` + store.SystemRoot + `
chmod 755 ` + store.SystemRoot + `
: > ` + store.SystemMarker + `

` + service + `
echo "higher-security mode is set up; ` + approve + `"
if [ -n "${SUDO_USER:-}" ] && su "$SUDO_USER" -c 'sudo -k -n true' 2>/dev/null; then
	echo "WARNING: $SUDO_USER can use sudo without a password, so an agent running as $SUDO_USER can approve its own installs" >&2
fi
`, nil
}
