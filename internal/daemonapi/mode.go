package daemonapi

import "github.com/pclarytx10/llmnet/internal/store"

// Mode says which security mode this machine is in and what its approvals
// hold against (design decision D1). It is said to people, and to agents so
// that they can pass it on.
type Mode struct {
	Name             string `json:"mode"` // standard or higher_security
	StopsAgents      string `json:"approval_stops"`
	DoesNotStopAgent string `json:"approval_does_not_stop"`
}

// CurrentMode is the mode this machine is set up in.
func CurrentMode() Mode { return modeFor(store.SystemInstalled()) }

func modeFor(system bool) Mode {
	if system {
		return Mode{"higher_security",
			"agents limited to llmnet's tools, and agents that can run programs as you",
			"an agent with root, or with sudo that asks for no password"}
	}
	return Mode{"standard",
		"agents limited to llmnet's tools",
		"an agent that can run programs as you: it can approve its own request, or change the policy and store"}
}

// Sentence is the mode in one line.
func (m Mode) Sentence() string {
	name := "Standard"
	if m.Name == "higher_security" {
		name = "Higher-security"
	}
	return name + " mode: approval stops " + m.StopsAgents + ". It does not stop " + m.DoesNotStopAgent + "."
}
