#!/bin/sh
# Run with sudo. Defines the right and starts the verifier as a LaunchDaemon
# running as "nobody", standing in for the llmnet system user.
set -eu
[ "$(id -u)" = 0 ] || { echo "run with: sudo $0" >&2; exit 1; }
here=$(cd "$(dirname "$0")" && pwd)
dir=/private/var/run/llmnet-authz-spike
label=org.llmnet.authz-spike
[ -x "$here/macosauthz" ] || { echo "build first: go build -o macosauthz ." >&2; exit 1; }

security authorizationdb write org.llmnet.approve < "$here/right.plist"

launchctl bootout system/$label 2>/dev/null || true
rm -rf "$dir"
install -d -m 755 "$dir"
install -d -m 755 -o nobody "$dir/run"
install -m 755 "$here/macosauthz" "$dir/macosauthz"
cat > "$dir/$label.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>$label</string>
	<key>UserName</key><string>nobody</string>
	<key>ProgramArguments</key>
	<array><string>$dir/macosauthz</string><string>verifier</string></array>
	<key>RunAtLoad</key><true/>
	<key>StandardErrorPath</key><string>$dir/run/verifier.log</string>
</dict>
</plist>
PLIST
chmod 644 "$dir/$label.plist"
launchctl bootstrap system "$dir/$label.plist"
echo "ready. now run, without sudo: $here/test.sh"
