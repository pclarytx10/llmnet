#!/bin/bash
# Re-run of test.sh step 4 alone. Run as yourself after sudo ./setup.sh.
here=$(cd "$(dirname "$0")" && pwd)
m=$here/macosauthz
[ "$(id -u)" != 0 ] || { echo "don't use sudo for this one" >&2; exit 1; }
exec > >(tee "$here/step4.log") 2>&1

"$m" check-right || { echo "stopping: run sudo ./setup.sh first" >&2; exit 1; }
cat <<'TEXT'

The requester authenticates first, then asks the daemon.
  Dialog 1 says "Requester pre-authorizing."            -> APPROVE it
  Dialog 2 says "llmnet wants to install a model. ..."  -> CANCEL it
If dialog 2 never appears and the result is approved=true, that is a FAILURE.
TEXT
printf 'press Return to start... '
read -r _
"$m" request -preauthorize

ask() {
	printf '%s ' "$1"
	read -r answer
	printf '\n  -> %s\n' "$answer"
}
echo
ask "How many dialogs did you see?"
ask "Did a dialog offer Touch ID? (yes/no)"
ask "Did dialog 2 show the same request code as the terminal? (yes/no)"
printf '\nNow run: sudo %s/teardown.sh\n' "$here"
