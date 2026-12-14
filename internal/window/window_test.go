package window

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pclarytx10/llmnet/internal/daemon"
)

func TestAsk(t *testing.T) {
	real := run
	t.Cleanup(func() { run = real })
	job := daemon.Job{Code: "K7-QX", Name: "org/model", Tier: "mirror_attested", Signer: "witness w",
		License: "gemma", ModelID: "abc", Expires: time.Now().Add(time.Minute)}
	button, fail := "", error(nil)
	var shown []string
	run = func(_ context.Context, script string, args ...string) (string, error) {
		if strings.Contains(script, "org/model") {
			t.Error("a value is part of the script")
		}
		if script == dialogScript {
			shown = args
		}
		return button, fail
	}
	for b, want := range map[string]daemon.Answer{
		"Approve": daemon.AnswerApprove, "Deny": daemon.AnswerDeny,
		"Later": daemon.AnswerLater, "": daemon.AnswerLater, "approve": daemon.AnswerLater,
	} {
		button = b
		if got, err := Ask(context.Background(), job); got != want || err != nil {
			t.Errorf("%q: %v %v", b, got, err)
		}
	}
	for _, part := range []string{"K7-QX", "org/model", "did NOT sign", "conditions", "abc", "witness w"} {
		if !strings.Contains(shown[0], part) {
			t.Errorf("window lacks %q:\n%s", part, shown[0])
		}
	}

	button, fail = "Approve", errors.New("no desktop")
	if got, err := Ask(context.Background(), job); got != daemon.AnswerLater || err == nil {
		t.Error("approved although the window failed:", got, err)
	}

	shown = nil
	job.Expires = time.Now()
	if got, _ := Ask(context.Background(), job); got != daemon.AnswerLater || shown != nil {
		t.Error("showed an expired request")
	}
	if !strings.Contains(dialogScript, `default button "Later"`) {
		t.Error("Return must not approve or deny")
	}
}
