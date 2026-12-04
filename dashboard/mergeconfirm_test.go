package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// D-132 §5.4-§5.7: the merge confirmation page.

type confirmEnv struct {
	*mergeEnv
	srv   *server
	token string
	key   string
}

// newConfirmEnv mints a live link for u-dev on trCodeOK and answers mark_dev_done with RECORDED.
func newConfirmEnv(t *testing.T) *confirmEnv {
	t.Helper()
	e := newMergeEnv(t)
	e.needsDevDone()
	key := e.merge(7, "dev", trCodeOK)
	e.sweep()
	if len(*e.sent) != 1 {
		t.Fatalf("fixture: no link was sent: %+v", *e.sent)
	}
	line := strings.Split((*e.sent)[0].Message, "\n")[1]
	token := line[strings.Index(line, "#")+1:]
	e.f.set(func(f *fakeTracker) {
		f.merge = func(r trMergeReq) trMergeAnswer {
			if r.DevDone {
				return trMergeAnswer{Outcome: mergeOutcomeRecorded, Task: f.tasks[r.Code]}
			}
			return trMergeAnswer{Outcome: mergeOutcomeNeedsDevDone, Task: f.tasks[r.Code], Nonce: "nonce-" + r.Person}
		}
	})
	srv, _ := newTestServer(t)
	srv.store, srv.tracker, srv.nt = e.st, e.l, e.n
	return &confirmEnv{mergeEnv: e, srv: srv, token: token, key: key}
}

func (c *confirmEnv) post(path string, form url.Values) *httptest.ResponseRecorder {
	c.t.Helper()
	return do(c.t, c.srv, "POST", path, form)
}

func (c *confirmEnv) look() *httptest.ResponseRecorder {
	return c.post("/m/look", url.Values{"token": {c.token}})
}

func (c *confirmEnv) act(action string) *httptest.ResponseRecorder {
	return c.post("/m/act", url.Values{"token": {c.token}, "action": {action}})
}

func TestMergeConfirmLookChangesNothing(t *testing.T) {
	c := newConfirmEnv(t)
	before, calls := c.row(c.key), c.f.calls()
	for i := 0; i < 2; i++ {
		w := c.look()
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "data-action=\"accept\"") ||
			!strings.Contains(w.Body.String(), "Dev One") || !strings.Contains(w.Body.String(), trCodeOK) {
			t.Fatalf("a look answered %d: %s", w.Code, w.Body.String())
		}
	}
	if after := c.row(c.key); after.ConfirmUsedAt != 0 || after.MergeNote != before.MergeNote || c.f.calls() != calls {
		t.Errorf("a look changed the row (%+v) or called the tracker (%d)", after, c.f.calls()-calls)
	}
}

func TestMergeConfirmAcceptOnce(t *testing.T) {
	c := newConfirmEnv(t)
	w := c.act("accept")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "development-done and its deployment status is MERGED") {
		t.Fatalf("an accept answered %d: %s", w.Code, w.Body.String())
	}
	calls := c.f.mergeCalls()
	last := calls[len(calls)-1]
	if !last.DevDone || last.Nonce != "nonce-u-dev" || last.Person != "u-dev" || last.Product != "DEMO" || last.Code != trCodeOK {
		t.Errorf("the accept sent %+v, want mark_dev_done with the stored code, product, person and nonce", last)
	}
	r := c.row(c.key)
	if r.MergeNote != MergeRecorded || r.ConfirmOutcome != "accepted:recorded" || r.ConfirmPerson != "" || confirmTaskOf(r.ConfirmTask).Nonce != "" {
		t.Errorf("after the accept the row is %+v; want recorded, no person, no nonce", r)
	}
	lastMsg := (*c.sent)[len(*c.sent)-1]
	if lastMsg.Phone != trNumberDev+"@s.whatsapp.net" || !strings.Contains(lastMsg.Message, "If this was not you") {
		t.Errorf("T1 after the accept is %+v, want the person's own number with the undo hint", lastMsg)
	}
	n := len(c.f.mergeCalls())
	if w := c.act("accept"); !strings.Contains(w.Body.String(), "Already answered") || len(c.f.mergeCalls()) != n {
		t.Errorf("a second act answered %s with %d new call(s)", w.Body.String(), len(c.f.mergeCalls())-n)
	}
}

func TestMergeConfirmAcceptAlready(t *testing.T) {
	c := newConfirmEnv(t)
	c.f.set(func(f *fakeTracker) {
		f.merge = func(r trMergeReq) trMergeAnswer { return trMergeAnswer{Outcome: mergeOutcomeAlready, Label: "Deployed Staging"} }
	})
	c.act("accept")
	if r := c.row(c.key); r.MergeNote != MergeAlready || r.ConfirmOutcome != "accepted:already" {
		t.Errorf("an ALREADY answer left %q/%q", r.MergeNote, r.ConfirmOutcome)
	}
	if m := (*c.sent)[len(*c.sent)-1].Message; !strings.Contains(m, "is already Deployed Staging") {
		t.Errorf("T1′ is %q", m)
	}
}

func TestMergeConfirmReject(t *testing.T) {
	c := newConfirmEnv(t)
	w := c.act("reject")
	if !strings.Contains(w.Body.String(), "Rejected") {
		t.Fatalf("a reject answered %s", w.Body.String())
	}
	r := c.row(c.key)
	if r.MergeNote != MergeRefused || r.ConfirmPerson != "" || confirmTaskOf(r.ConfirmTask).Nonce != "" || r.ConfirmOutcome != confirmRejected {
		t.Errorf("after a reject the row is %+v", r)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		calls := c.f.mergeCalls()
		if last := calls[len(calls)-1]; !last.DevDone && last.Nonce == "nonce-u-dev" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if calls := c.f.mergeCalls(); calls[len(calls)-1].DevDone || calls[len(calls)-1].Nonce != "nonce-u-dev" {
		t.Errorf("a reject did not void the nonce: %+v", calls[len(calls)-1])
	}
	if w := c.look(); !strings.Contains(w.Body.String(), "Already answered") {
		t.Errorf("after a reject a look answered %s", w.Body.String())
	}
}

func TestMergeConfirmBindingAssigneeOrGrantChanged(t *testing.T) {
	for _, cs := range []struct {
		name, want string
		setup      func(c *confirmEnv)
	}{
		{"binding changed", "binding changed", func(c *confirmEnv) {
			if _, err := c.st.SetThirdParty(context.Background(), "p-1", ThirdPartyLink{Kind: ThirdPartyTaskTracker, Enabled: true, Connection: "acme", ProductCode: "SHOP"}, testEmail); err != nil {
				c.t.Fatal(err)
			}
		}},
		{"no longer assigned", "no longer assigned", func(c *confirmEnv) {
			t1 := c.f.tasks[trCodeOK]
			t1.Assignees = []string{"u-qa"}
			c.f.set(func(f *fakeTracker) { f.tasks[trCodeOK] = t1 })
		}},
		{"confirmations not granted", "does not accept confirmations", func(c *confirmEnv) {
			cl := c.l.conns["acme"].cl
			cl.mergeMu.Lock()
			cl.devDoneOffUntil = time.Now().Add(time.Hour)
			cl.mergeMu.Unlock()
		}},
	} {
		c := newConfirmEnv(t)
		cs.setup(c)
		n := len(c.f.mergeCalls())
		w := c.act("accept")
		if !strings.Contains(w.Body.String(), cs.want) {
			t.Errorf("%s: the page says %s", cs.name, w.Body.String())
		}
		for _, call := range c.f.mergeCalls()[n:] {
			if call.DevDone {
				t.Errorf("%s: mark_dev_done was sent", cs.name)
			}
		}
		if r := c.row(c.key); r.MergeNote != MergeRefused || r.ConfirmPerson != "" {
			t.Errorf("%s: the row is %q, person %q", cs.name, r.MergeNote, r.ConfirmPerson)
		}
	}
}

func TestMergeConfirmExpiredUnknownMalformed(t *testing.T) {
	c := newConfirmEnv(t)
	c.st.mu.Lock()
	x := c.st.pullRequests[c.key]
	x.ConfirmExpires = time.Now().Add(-time.Minute).Unix()
	c.st.pullRequests[c.key] = x
	c.st.mu.Unlock()
	if w := c.look(); w.Code != http.StatusGone || !strings.Contains(w.Body.String(), "expired") {
		t.Errorf("an expired link answered %d %s", w.Code, w.Body.String())
	}
	if w := c.post("/m/look", url.Values{"token": {strings.Repeat("A", 43)}}); w.Code != http.StatusNotFound {
		t.Errorf("an unknown token answered %d", w.Code)
	}
	before := c.row(c.key)
	for _, form := range []url.Values{{"token": {"short"}}, {"token": {c.token}, "action": {"approve"}}} {
		path := "/m/act"
		if _, ok := form["action"]; !ok {
			path = "/m/look"
		}
		if w := c.post(path, form); w.Code != http.StatusBadRequest {
			t.Errorf("%v answered %d, want 400", form, w.Code)
		}
	}
	if after := c.row(c.key); after.ConfirmUsedAt != before.ConfirmUsedAt || after.MergeNote != before.MergeNote {
		t.Error("a malformed request consumed the token")
	}
}

func TestMergeConfirmReleasedAndCooldown(t *testing.T) {
	c := newConfirmEnv(t)
	c.f.set(func(f *fakeTracker) { f.mergeForce = "14" })
	w := c.act("accept")
	if !strings.Contains(w.Body.String(), "did not answer") {
		t.Fatalf("an unavailable tracker answered %s", w.Body.String())
	}
	r := c.row(c.key)
	if r.MergeNote != MergeConfirm || r.ConfirmPerson != "u-dev" || confirmTaskOf(r.ConfirmTask).Nonce == "" || r.ConfirmUsedAt != 0 ||
		!strings.HasPrefix(r.ConfirmOutcome, confirmReleased) {
		t.Fatalf("a released token is %+v; want confirm with the person and the nonce kept", r)
	}
	c.f.set(func(f *fakeTracker) { f.mergeForce = "" })
	n := c.f.calls()
	if w := c.act("accept"); !strings.Contains(w.Body.String(), "Try again in a minute") || c.f.calls() != n {
		t.Errorf("an act inside the cooldown answered %s with %d call(s)", w.Body.String(), c.f.calls()-n)
	}
	// After the cooldown (and the merge pause the failure set) the accept goes through; a replayed
	// nonce that the tracker answers RECORDED is recorded as accepted.
	c.st.mu.Lock()
	x := c.st.pullRequests[c.key]
	x.ConfirmOutcome = confirmReleased + "1"
	c.st.pullRequests[c.key] = x
	c.st.mu.Unlock()
	cl := c.l.conns["acme"].cl
	cl.mergeMu.Lock()
	cl.mergePauseUntil = time.Time{}
	cl.mergeMu.Unlock()
	if w := c.act("accept"); !strings.Contains(w.Body.String(), "MERGED") {
		t.Errorf("after the cooldown the accept answered %s", w.Body.String())
	}
	if r := c.row(c.key); r.ConfirmOutcome != "accepted:recorded" {
		t.Errorf("the outcome is %q", r.ConfirmOutcome)
	}
}

func TestMergeConfirmAcceptRacesExpiry(t *testing.T) {
	c := newConfirmEnv(t)
	// The tracker writes; meanwhile the sweep expires the row (step 0).
	c.f.set(func(f *fakeTracker) {
		f.merge = func(r trMergeReq) trMergeAnswer {
			if r.DevDone {
				_, _ = c.st.SetMergeState(context.Background(), "p-1", c.key, MergePatch{IfNote: MergeConfirm, Note: MergeExpired, Outcome: MergeExpired})
				return trMergeAnswer{Outcome: mergeOutcomeRecorded}
			}
			return trMergeAnswer{Outcome: mergeOutcomeNeedsDevDone, Nonce: "n"}
		}
	})
	sent := len(*c.sent)
	c.act("accept")
	if r := c.row(c.key); r.ConfirmOutcome != "accepted:recorded" || r.MergeNote != MergeRecorded {
		t.Errorf("an accept that raced the expiry left %q/%q, want the tracker's write recorded", r.MergeNote, r.ConfirmOutcome)
	}
	if len(*c.sent) != sent+1 || !strings.Contains((*c.sent)[sent].Message, "MERGED") {
		t.Errorf("the person was not told of the write: %+v", (*c.sent)[sent:])
	}
	// A second act while an accept is in flight is "busy".
	c2 := newConfirmEnv(t)
	c2.st.mu.Lock()
	x := c2.st.pullRequests[c2.key]
	x.ConfirmUsedAt, x.ConfirmOutcome = time.Now().Unix(), confirmAccepting
	c2.st.pullRequests[c2.key] = x
	c2.st.mu.Unlock()
	if w := c2.act("accept"); !strings.Contains(w.Body.String(), "being sent") {
		t.Errorf("an act during an accept answered %s", w.Body.String())
	}
	// An accept stuck for 30 s shows the buttons again.
	c2.st.mu.Lock()
	x = c2.st.pullRequests[c2.key]
	x.ConfirmUsedAt = time.Now().Add(-time.Minute).Unix()
	c2.st.pullRequests[c2.key] = x
	c2.st.mu.Unlock()
	if w := c2.look(); !strings.Contains(w.Body.String(), "data-action=\"accept\"") {
		t.Errorf("an interrupted accept does not offer the buttons again: %s", w.Body.String())
	}
}

func TestMergeConfirmHeadersLimitsEscaping(t *testing.T) {
	c := newConfirmEnv(t)
	for _, w := range []*httptest.ResponseRecorder{do(t, c.srv, "GET", "/m", nil), c.look()} {
		h := w.Header()
		if h.Get("Cache-Control") != "no-store" || h.Get("Referrer-Policy") != "no-referrer" || h.Get("X-Robots-Tag") != "noindex, nofollow" ||
			h.Get("Content-Security-Policy") != confirmCSP {
			t.Errorf("an answer's headers are %v", h)
		}
	}
	if w := do(t, c.srv, "GET", "/m", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "confirm.js") ||
		strings.Contains(w.Body.String(), c.token) {
		t.Errorf("the shell answered %d or holds the token", w.Code)
	}
	r := httptest.NewRequest("POST", "/m/act", strings.NewReader("token="+c.token+"&action=accept"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://evil.example")
	rw := httptest.NewRecorder()
	c.srv.routes().ServeHTTP(rw, r)
	if rw.Code != http.StatusForbidden {
		t.Errorf("a cross-origin act answered %d, want 403", rw.Code)
	}
	if w := c.post("/m/look", url.Values{"token": {c.token}, "pad": {strings.Repeat("x", 2048)}}); w.Code != http.StatusBadRequest {
		t.Errorf("a body over 1 KiB answered %d", w.Code)
	}
	// Hostile values render as text.
	c.st.mu.Lock()
	x := c.st.pullRequests[c.key]
	x.Title = `<script>alert(1)</script>`
	ct := confirmTaskOf(x.ConfirmTask)
	ct.Title = `<img src=x onerror=alert(1)>`
	x.ConfirmTask = ct.json()
	c.st.pullRequests[c.key] = x
	c.st.mu.Unlock()
	body := c.look().Body.String()
	if strings.Contains(body, "<script>alert") || strings.Contains(body, "<img src=x") {
		t.Errorf("a hostile title rendered as markup: %s", body)
	}
	// The limiter: the 31st request in a minute from one source answers 429; another source does not.
	l := &confirmLimiter{}
	for i := 0; i < confirmPerMinute; i++ {
		if !l.allow("192.0.2.1") {
			t.Fatalf("request %d was refused", i+1)
		}
	}
	if l.allow("192.0.2.1") || !l.allow("192.0.2.2") {
		t.Error("the per-source limit is not 30 a minute, or it is shared between sources")
	}
}
