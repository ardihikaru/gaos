package main

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// A reply lost on the network is not a failed turn: GAOS asks again under the
// same request id, and never starts another provider beside a turn that may be
// running.

// chainOf wires ad to a profile whose two steps fall back on every reason.
func chainOf(t *testing.T, ad *AIMAdapter) {
	t.Helper()
	st := NewMemStore(1)
	sealer, _ := newAIProfileSealerFromBase64(testAIKeyBase64())
	on := []string{aiFallbackQuota, aiFallbackUnavailable}
	if _, err := st.SaveAIProfile(context.Background(), AIProfile{ID: "chain-1", Name: "Two steps",
		GatewayType: aiGatewayAIManager, BaseURL: ad.Client.Base, AuthType: aiAuthNone,
		DefaultTier: aiTierStandard, IsDefault: true,
		Chain: []FallbackStep{{Provider: "pool-a", StandardModel: "m-a", FallbackOn: on},
			{Provider: "pool-b", StandardModel: "m-b", FallbackOn: on}},
	}, -1, false, "admin@example.com"); err != nil {
		t.Fatal(err)
	}
	ad.Router = &AIProfileRouter{Store: st, Sealer: sealer, Tenant: "t1", Switch: switchedOnFlag(), AllowPrivate: true}
}

// TC-1302
func TestALostSubmitReplyIsSentAgainUnderTheSameID(t *testing.T) {
	for _, proxy := range []bool{false, true} {
		f, ad := newFakeAIM(t)
		chainOf(t, ad)
		f.loseSubmits, f.proxy = 2, proxy
		f.reply = chatReply(handoffBlock("T-1", "R-1"), "0.1", "")
		att, err := ad.Dispatch(context.Background(), gatewayCleared(t))
		if err != nil || att.Outcome() != HandoffComplete {
			t.Fatalf("proxy=%v: a lost 202 gave %+v %v, want the completed turn", proxy, att, err)
		}
		if id := ad.RequestIDFor("R-1"); len(f.posts) != 1 || f.posts[id] != 3 {
			t.Fatalf("proxy=%v: posts by request id %v, want three under %s and no other", proxy, f.posts, id)
		}
	}
}

// TC-1303
func TestALostPollKeepsTheTurn(t *testing.T) {
	for _, proxy := range []bool{false, true} {
		f, ad := newFakeAIM(t)
		chainOf(t, ad)
		f.losePolls, f.pending, f.proxy = 3, 1, proxy
		f.reply = chatReply(handoffBlock("T-1", "R-1"), "0.1", "")
		att, err := ad.Dispatch(context.Background(), gatewayCleared(t))
		if err != nil || att.Outcome() != HandoffComplete || att.Provider == "pool-b" {
			t.Fatalf("proxy=%v: a lost poll gave %+v %v, want the first provider's completed turn", proxy, att, err)
		}
		if len(f.bodies) != 1 || f.losePolls != 0 {
			t.Fatalf("proxy=%v: %d turn(s) sent with %d poll(s) still to lose, want one turn and none", proxy, len(f.bodies), f.losePolls)
		}
	}
}

// TC-1304
func TestAnUnreachableGatewayStartsNoOtherProvider(t *testing.T) {
	const always = 1 << 30
	for _, c := range []struct {
		name           string
		submits, polls int
		status         int
		want           string // the last provider asked
	}{
		{"no submit answered", always, 0, 0, "pool-a"},
		{"no poll answered", 0, always, 0, "pool-a"},
		// ai-manager's own failure ended the turn, so the next provider runs.
		{"ai-manager failed the turn", 0, 0, http.StatusBadGateway, "pool-b"},
	} {
		f, ad := newFakeAIM(t)
		chainOf(t, ad)
		ad.Deadline = 100 * time.Millisecond
		f.loseSubmits, f.losePolls, f.status, f.reply = c.submits, c.polls, c.status, `{"error":"the provider failed"}`
		att, err := ad.Dispatch(context.Background(), gatewayCleared(t))
		if err != nil || att.Failure != SigGatewayFailed {
			t.Fatalf("%s: %+v %v, want a failed attempt with %s", c.name, att, err, SigGatewayFailed)
		}
		f.mu.Lock()
		if last := f.bodies[len(f.bodies)-1].Provider; last != c.want {
			t.Fatalf("%s: the last provider asked was %q, want %q", c.name, last, c.want)
		}
		f.mu.Unlock()
	}
}

// TC-1305
func TestALostAnswerReplyIsSentAgainAsAnAnswer(t *testing.T) {
	f, ad := newFakeAIM(t)
	f.loseSubmits = 2
	err := ad.submitWith(context.Background(), ad.Client, "req-1", ChatRequest{Prompt: "go on", SessionID: "s-1"},
		&PacketAnswer{QuestionID: "q-1", Choice: 1})
	if err != nil || len(f.answers["q-1"]) != 3 || len(f.bodies) != 0 {
		t.Fatalf("%v with %d answer(s) and %d plain turn(s), want the answer three times and no plain turn", err, len(f.answers["q-1"]), len(f.bodies))
	}
	for _, a := range f.answers["q-1"] {
		if a.RequestID != "req-1" {
			t.Fatalf("an answer was sent again under %q, want req-1", a.RequestID)
		}
	}
}
