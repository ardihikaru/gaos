package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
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
		f.loseSubmits, f.pending, f.proxy = 1, 2, proxy
		f.reply = chatReply(handoffBlock("T-1", "R-1"), "0.1", "")
		att, err := ad.Dispatch(context.Background(), gatewayCleared(t))
		if err != nil || att.Outcome() != HandoffComplete {
			t.Fatalf("proxy=%v: a lost 202 gave %+v %v, want the completed turn", proxy, att, err)
		}
		if id := ad.RequestIDFor("R-1"); len(f.posts) != 1 || f.posts[id] != 1 {
			t.Fatalf("proxy=%v: posts by request id %v, want one under %s: the turn was there to be asked about", proxy, f.posts, id)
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

const always = 1 << 30

// TC-1304
func TestAnUnreachableGatewayStartsNoOtherProvider(t *testing.T) {
	for _, c := range []struct {
		name           string
		pending, polls int
		status         int
		deadline       time.Duration // room to send the turn first, on a busy host too
		want           string        // the last provider asked
	}{
		{"no poll answered", 0, always, 0, 500 * time.Millisecond, "pool-a"},
		{"still running at the deadline", always, 0, 0, 500 * time.Millisecond, "pool-a"},
		// ai-manager's own failure ended the turn, so the next provider runs.
		{"ai-manager failed the turn", 0, 0, http.StatusBadGateway, 5 * time.Second, "pool-b"},
	} {
		f, ad := newFakeAIM(t)
		chainOf(t, ad)
		ad.Deadline = c.deadline
		f.pending, f.losePolls, f.status, f.reply = c.pending, c.polls, c.status, `{"error":"the provider failed"}`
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
	f.loseSubmits, f.reply = 1, chatReply("ok", "0.1", "")
	post := ad.poster(ad.Client, "req-1", ChatRequest{Prompt: "go on", SessionID: "s-1"}, &PacketAnswer{QuestionID: "q-1", Choice: 1})
	reply, err := ad.follow(context.Background(), ad.Client, "req-1", post)
	if got := f.answers["q-1"]; err != nil || reply.Text != "ok" || len(got) != 1 || got[0].RequestID != "req-1" || len(f.bodies) != 0 {
		t.Fatalf("%q %v with answers %+v and %d plain turn(s), want the turn of the one answer and no plain turn", reply.Text, err, got, len(f.bodies))
	}
}

// TC-1319
func TestNothingIsSentToAGatewayThatIsDown(t *testing.T) {
	for _, proxy := range []bool{false, true} {
		s, f, ad, desk := turnStore(t)
		chainOf(t, ad)
		ad.SendWithin, f.proxy = 30*time.Millisecond, proxy
		f.lostAsks = always
		_, err := s.superviseRun(context.Background(), ad, desk, turnCleared(t, s, desk, "t-1", 1), 1)
		if !errors.Is(err, errNothingSent) || len(f.posts) != 0 {
			t.Fatalf("proxy=%v: a gateway that is down gave %v after posts %v; want nothing sent", proxy, err, f.posts)
		}
		if r := waitForRun(t, s, runIDFor("t-1", 1), RunStatusExited); r.FailureSignature != "run-not-started" {
			t.Fatalf("proxy=%v: the run ended %q, want run-not-started", proxy, r.FailureSignature)
		}
	}
	// The first step ran and failed, then the gateway went away: that attempt is the run's.
	f, ad := newFakeAIM(t)
	chainOf(t, ad)
	ad.SendWithin = 500 * time.Millisecond // the first step must be sent within it
	f.status, f.reply = http.StatusBadGateway, `{"error":"the provider failed"}`
	f.onResult = func() { f.lostAsks = always }
	att, err := ad.Dispatch(context.Background(), gatewayCleared(t))
	if err != nil || att.Failure != SigGatewayFailed || att.Provider != "pool-a" || len(f.posts) != 1 {
		t.Fatalf("a later step that was not sent gave %+v %v after posts %v; want the first step's failed attempt", att, err, f.posts)
	}
}

// TC-1320
func TestASubmitThatNeverArrivedIsSentAgain(t *testing.T) {
	for _, proxy := range []bool{false, true} {
		f, ad := newFakeAIM(t)
		chainOf(t, ad)
		f.missSubmits, f.proxy = 2, proxy
		f.reply = chatReply(handoffBlock("T-1", "R-1"), "0.1", "")
		att, err := ad.Dispatch(context.Background(), gatewayCleared(t))
		if id := ad.RequestIDFor("R-1"); err != nil || att.Outcome() != HandoffComplete || len(f.posts) != 1 || f.posts[id] != 3 {
			t.Fatalf("proxy=%v: %+v %v after posts %v; want the third post under %s completed", proxy, att, err, f.posts, id)
		}
	}
}

// TC-1321
func TestARunningTurnIsNotGivenUp(t *testing.T) {
	f, ad := newFakeAIM(t)
	chainOf(t, ad)
	// The turn runs longer than SendWithin, which still leaves a busy host room to send it.
	ad.SendWithin, ad.PollEvery = 500*time.Millisecond, 15*time.Millisecond
	f.pending, f.reply = 50, chatReply(handoffBlock("T-1", "R-1"), "0.1", "")
	att, err := ad.Dispatch(context.Background(), gatewayCleared(t))
	if err != nil || att.Outcome() != HandoffComplete || len(f.bodies) != 1 {
		t.Fatalf("a slow turn gave %+v %v after %d turn(s); want it completed by the one that was sent", att, err, len(f.bodies))
	}
}

// TC-1322
func TestAnOutageKeepsTheAcceptedTurn(t *testing.T) {
	f, ad := newFakeAIM(t)
	chainOf(t, ad)
	// The outage outlasts SendWithin, which still leaves a busy host room to send the turn.
	ad.SendWithin, ad.PollEvery = 500*time.Millisecond, 25*time.Millisecond
	f.losePolls, f.reply = 20, chatReply(handoffBlock("T-1", "R-1"), "0.1", "")
	f.onPost = func() { f.unauthorized = 5 }
	att, err := ad.Dispatch(context.Background(), gatewayCleared(t))
	if err != nil || att.Outcome() != HandoffComplete || len(f.bodies) != 1 || f.losePolls != 0 || f.unauthorized != 0 {
		t.Fatalf("after an outage: %+v %v, %d turn(s); want the result of the accepted turn", att, err, len(f.bodies))
	}
}

// TC-1323
func TestAProxys404IsNotALostTurn(t *testing.T) {
	f, ad := newFakeAIM(t)
	f.reply = chatReply(handoffBlock("T-1", "R-1"), "0.1", "")
	n := 0
	ad.Client.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			n++
		}
		if r.Method == http.MethodGet && (n <= 3 || n == 5) { // before the submit, and in the poll
			return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}, Request: r,
				Body: io.NopCloser(strings.NewReader("404 page not found"))}, nil
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
	att, err := ad.Dispatch(context.Background(), gatewayCleared(t))
	if err != nil || att.Outcome() != HandoffComplete || len(f.bodies) != 1 {
		t.Fatalf("a proxy's 404 gave %+v %v after %d turn(s); want it asked again and the turn completed", att, err, len(f.bodies))
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TC-1324
func TestARefusedSubmitIsAskedAbout(t *testing.T) {
	for _, taken := range []bool{true, false} {
		f, ad := newFakeAIM(t)
		chainOf(t, ad)
		f.submit, f.takenAnyway = http.StatusBadGateway, taken
		f.onPost = func() {
			if !taken && len(f.bodies) == 2 {
				f.submit = 0
			}
		}
		f.reply = chatReply(handoffBlock("T-1", "R-1"), "0.1", "")
		att, err := ad.Dispatch(context.Background(), gatewayCleared(t))
		want := 2
		if taken {
			want = 1
		}
		if err != nil || att.Outcome() != HandoffComplete || len(f.bodies) != want {
			t.Fatalf("a submit answered 502, taken=%v: %+v %v after %d turn(s); want it completed after %d", taken, att, err, len(f.bodies), want)
		}
	}
}
