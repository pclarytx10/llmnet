#!/bin/bash
# Run as yourself (no sudo) from a terminal on the Mac's own screen.
here=$(cd "$(dirname "$0")" && pwd)
m=$here/macosauthz
log=/private/var/run/llmnet-authz-spike/run/verifier.log
exec > >(tee "$here/results.log") 2>&1

step() {
	printf '\n=== %s\nDO: %s\nEXPECT: %s\n' "$1" "$2" "$3"
	printf 'press Return to start... '
	read -r _
}

[ "$(id -u)" != 0 ] || { echo "don't use sudo for this one" >&2; exit 1; }
sw_vers -productVersion
"$m" check-right || { echo "stopping: fix the definition check first" >&2; exit 1; }

step "1. approve" \
	"compare the code in the dialog with the one printed here, then approve. Note whether Touch ID is offered" \
	"approved=true"
"$m" request

step "2. cancel" "click Cancel in the dialog" "approved=false, canceled"
"$m" request

step "3. same ref twice" "approve the first dialog, CANCEL the second" \
	"a second dialog appears; approved=true, then approved=false"
"$m" request -repeat 2

step "4. requester authenticates first" \
	"approve the first dialog (the requester's own), CANCEL the second (the daemon's)" \
	"a second dialog appears and approved=false. approved=true without one would be a FAILURE"
"$m" request -preauthorize

step "5. wrong password" "enter a wrong password a few times, then Cancel" "approved=false"
"$m" request

step "6. squat on a new right" "nothing; no password should be asked" \
	"the write succeeds (any user may add a right) and check-right refuses it"
security authorizationdb write org.llmnet.spike.squat allow
"$m" check-right -right org.llmnet.spike.squat

step "7. overwrite the real right" "if asked for an admin password, click Cancel" \
	"the write fails and the definition is still acceptable"
security authorizationdb write org.llmnet.approve allow
"$m" check-right

printf '\n=== verifier log (running as nobody)\n'
cat "$log"
printf '\nDone. Results are in %s\nNow run: sudo %s/teardown.sh\n' "$here/results.log" "$here"
