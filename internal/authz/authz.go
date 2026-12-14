// Package authz has a person approve an install in a dialog that macOS draws
// (design decision D2, spikes/macos-authz).
//
// The client creates an empty authorization reference and sends its external
// form to the daemon. The daemon asks macOS for the right on that reference, so
// the answer comes from the system and never from the client.
package authz

import "errors"

// Right is the authorization right an approval needs.
const Right = "org.llmnet.approve"

// FormSize is the length of an authorization reference's external form.
const FormSize = 32

var (
	// ErrRefused means the person did not authenticate. A wrong password
	// ends the same way as Cancel.
	ErrRefused = errors.New("not approved in the macOS dialog")
	// ErrNoDialog means macOS had nowhere to show the dialog.
	ErrNoDialog = errors.New("macOS can't show a dialog for this session")
	// ErrUnsupported means this build can't ask.
	ErrUnsupported = errors.New("this build of llmnet can't show the macOS dialog")
)

// RightPlist is how Right must be defined. Only root can write it once it
// exists, but any user can create a right that doesn't exist yet, so Ask
// checks the definition every time.
//
// timeout 0 and shared false make macOS ask again for every approval.
const RightPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>class</key>
	<string>user</string>
	<key>comment</key>
	<string>llmnet: approve one model install</string>
	<key>session-owner</key>
	<true/>
	<key>authenticate-user</key>
	<true/>
	<key>allow-root</key>
	<false/>
	<key>shared</key>
	<false/>
	<key>timeout</key>
	<integer>0</integer>
</dict>
</plist>
`
