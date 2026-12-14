#!/bin/sh
# Run with sudo. Removes everything setup.sh and test.sh added.
[ "$(id -u)" = 0 ] || { echo "run with: sudo $0" >&2; exit 1; }
launchctl bootout system/org.llmnet.authz-spike 2>/dev/null
rm -rf /private/var/run/llmnet-authz-spike
security authorizationdb remove org.llmnet.approve
security authorizationdb remove org.llmnet.spike.squat
echo "removed"
