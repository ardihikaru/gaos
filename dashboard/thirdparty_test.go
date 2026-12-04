package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// TC-844: the binding (D-104 §3, D-118 §5): its checks, the (profile, code) pair rule, the event,
// the admin gate, the cache cleared on a change, and the Product document property under ArcadeDB.
func TestThirdPartyBinding(t *testing.T) {
	ctx := context.Background()
	st := NewMemStore(1)
	ps, _ := st.Products(ctx)
	if len(ps) < 2 {
		t.Fatalf("fixture: %d products, want two", len(ps))
	}
	a, b := ps[0].ID, ps[1].ID
	on := func(code string) ThirdPartyLink {
		return ThirdPartyLink{Kind: ThirdPartyTaskTracker, Enabled: true, Connection: "acme", ProductCode: code}
	}
	if _, err := st.SetThirdParty(ctx, a, ThirdPartyLink{Kind: "jira", Enabled: true, ProductCode: "DEMO"}, testEmail); !errors.Is(err, ErrRejected) {
		t.Errorf("an unknown kind gave %v, want a rejection", err)
	}
	for _, code := range []string{"", "-DEMO", "DE MO", "DEMO<b>", strings.Repeat("A", 33)} {
		if _, err := st.SetThirdParty(ctx, a, on(code), testEmail); !errors.Is(err, ErrRejected) {
			t.Errorf("the product code %q gave %v, want a rejection", code, err)
		}
	}
	if _, err := st.SetThirdParty(ctx, "p-404", on("DEMO"), testEmail); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown product gave %v, want ErrNotFound", err)
	}
	res, err := st.SetThirdParty(ctx, a, on("DEMO"), testEmail)
	if err != nil || res.Master == nil || len(res.Master.ThirdParty) != 1 || len(res.NewEvents) != 1 {
		t.Fatalf("binding %s answered %+v %v", a, res, err)
	}
	ev := res.NewEvents[0]
	if ev.Type != ThirdPartyConfigured || ev.Payload.Rule != "third-party-config" || ev.Payload.Reason != "kind=task-tracker enabled=true connection=acme code=DEMO" ||
		strings.Contains(ev.Payload.Actor, "@") {
		t.Errorf("the event is %s %+v; want ThirdPartyConfigured naming the values and the actor's alias", ev.Type, ev.Payload)
	}
	if _, err := st.SetThirdParty(ctx, b, on("demo"), testEmail); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), a) {
		t.Errorf("a second enabled binding of the same pair gave %v, want ErrConflict naming %s", err, a)
	}
	if _, err := st.SetThirdParty(ctx, b, ThirdPartyLink{Kind: ThirdPartyTaskTracker, Connection: "acme", ProductCode: "DEMO"}, testEmail); err != nil {
		t.Errorf("a disabled binding of the same pair on a second product must be allowed: %v", err)
	}
	if _, err := st.SetThirdParty(ctx, a, ThirdPartyLink{Kind: ThirdPartyTaskTracker, Connection: "acme", ProductCode: "DEMO"}, testEmail); err != nil {
		t.Fatal(err)
	}
	if m, _ := st.Master(ctx, a); len(m.ThirdParty) != 1 || m.ThirdParty[0].Enabled || m.ThirdParty[0].ProductCode != "DEMO" {
		t.Errorf("disabling must keep the entry with enabled=false, got %+v", m.ThirdParty)
	}
	if _, err := st.SetThirdParty(ctx, b, on("DEMO"), testEmail); err != nil {
		t.Errorf("once the first is disabled the second may enable the pair: %v", err)
	}
	if _, err := (readOnly{st}).SetThirdParty(ctx, a, on("DEMO"), testEmail); !errors.Is(err, ErrRejected) {
		t.Errorf("a read-only store gave %v, want a rejection", err)
	}

	// The route.
	srv, sst := newTestServer(t)
	root := t.TempDir()
	writeProfile(t, root, "acme", trProfileFiles("127.0.0.1:1", a+" *\n"+b+" *\n"))
	profiles, _ := loadTrackerProfiles(root, func(string, ...any) {})
	srv.tracker = newTrackerLink(sst, profiles)
	srv.tracker.checks.put(taskCheckKey("acme", "DEMO", "DEMO-FEATURE-00001"), taskCheck{Result: "ok", At: time.Now()})
	form := url.Values{"kind": {"task-tracker"}, "enabled": {"on"}, "connection": {"acme"}, "productCode": {"DEMO"}}
	path := "/products/" + a + "/third-party"
	t.Setenv("GAOS_AUTOFIX_ADMINS", "")
	if rec := do(t, srv, "POST", path, form); rec.Code != http.StatusUnauthorized && rec.Code != http.StatusSeeOther && rec.Code != http.StatusFound {
		t.Errorf("no session answered %d, want it refused", rec.Code)
	}
	if rec := do(t, srv, "POST", path, form, boCookies()...); rec.Code != http.StatusForbidden {
		t.Errorf("a signed-in account that is not an auto-fix admin answered %d, want 403", rec.Code)
	}
	autoFixAdminsFile(t, 0o600, testEmail)
	if rec := do(t, srv, "POST", path, form, boCookies()...); rec.Code != http.StatusOK {
		t.Fatalf("an admin's binding answered %d %s", rec.Code, rec.Body)
	}
	if m, _ := sst.Master(ctx, a); len(m.ThirdParty) != 1 || !m.ThirdParty[0].Enabled {
		t.Errorf("the route did not save the binding: %+v", m.ThirdParty)
	}
	if n := srv.tracker.checks.len(); n != 0 {
		t.Errorf("the validation cache kept %d entr(ies) across a binding change", n)
	}
	if rec := do(t, srv, "POST", "/products/"+b+"/third-party", form, boCookies()...); rec.Code != http.StatusConflict {
		t.Errorf("a second enabled binding of the pair through the route answered %d, want 409", rec.Code)
	}
	bad := url.Values{"kind": {"task-tracker"}, "enabled": {"on"}, "connection": {"acme"}, "productCode": {"DE MO"}}
	if rec := do(t, srv, "POST", "/products/"+b+"/third-party", bad, boCookies()...); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a bad code through the route answered %d, want 422", rec.Code)
	}

	// ArcadeDB: the binding is a schema-less Product document property, and the load reads it.
	var mu sync.Mutex
	var bodies []string
	g := &fakeGraph{}
	s, _, pid := arcadeOver(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		r.Body = io.NopCloser(bytes.NewReader(raw))
		g.handler(w, r)
	})
	if _, err := s.SetThirdParty(ctx, pid, on("DEMO"), testEmail); err != nil {
		t.Fatalf("SetThirdParty under ArcadeDB: %v", err)
	}
	mu.Lock()
	all := strings.Join(bodies, "\n")
	mu.Unlock()
	if !strings.Contains(all, "thirdParty = :p") || !strings.Contains(all, `"productCode":"DEMO"`) || !strings.Contains(all, "INSERT INTO Event") {
		t.Errorf("the graph write carries no thirdParty property or no event: %.600s", all)
	}
	if !strings.Contains(arcadeProductSelect(), "thirdParty") {
		t.Error("the Product load does not select thirdParty")
	}
}

// TC-1010: one enabled binding per (profile, product code) pair, the code without regard to case.
func TestSetThirdPartyPairConflict(t *testing.T) {
	ctx := context.Background()
	st := NewMemStore(1)
	ps, _ := st.Products(ctx)
	a, b := ps[0].ID, ps[1].ID
	link := func(conn, code string) ThirdPartyLink {
		return ThirdPartyLink{Kind: ThirdPartyTaskTracker, Enabled: true, Connection: conn, ProductCode: code}
	}
	if _, err := st.SetThirdParty(ctx, a, link("acme", "DEMO"), testEmail); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetThirdParty(ctx, b, link("acme", "Demo"), testEmail); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), a) {
		t.Errorf("the same pair in another case gave %v, want 409 naming %s", err, a)
	}
	if _, err := st.SetThirdParty(ctx, b, link("acme", "OTHER"), testEmail); err != nil {
		t.Errorf("the same profile with another code must be accepted: %v", err)
	}
	if _, err := st.SetThirdParty(ctx, b, link("beta", "DEMO"), testEmail); err != nil {
		t.Errorf("another profile with the same code must be accepted: %v", err)
	}
}

// TC-1011: enabling needs a valid, installed profile that allows the product and code; a disabled
// save needs none; an unknown kind is dropped; an entry with no connection is not ready.
func TestSaveThirdPartyNeedsAnAllowedConnection(t *testing.T) {
	ctx := context.Background()
	srv, sst := newTestServer(t)
	ps, _ := sst.Products(ctx)
	a, b := ps[0].ID, ps[1].ID
	root := t.TempDir()
	writeProfile(t, root, "acme", trProfileFiles("127.0.0.1:1", a+" DEMO\n"))
	profiles, _ := loadTrackerProfiles(root, func(string, ...any) {})
	srv.tracker = newTrackerLink(sst, profiles)
	autoFixAdminsFile(t, 0o600, testEmail)
	post := func(id string, v url.Values) (int, string) {
		t.Helper()
		rec := do(t, srv, "POST", "/products/"+id+"/third-party", v, boCookies()...)
		return rec.Code, rec.Body.String()
	}
	form := func(enabled, conn, code string) url.Values {
		return url.Values{"kind": {"task-tracker"}, "enabled": {enabled}, "connection": {conn}, "productCode": {code}}
	}
	for _, c := range []struct {
		id   string
		v    url.Values
		want string
	}{
		{a, form("on", "Bad_Name", "DEMO"), "the connection name is 1 to 32"},
		{a, form("on", "gone", "DEMO"), "no connection named gone is installed"},
		{b, form("on", "acme", "DEMO"), "connection acme does not allow product " + b + " with code DEMO"},
		{a, form("on", "acme", "OTHER"), "connection acme does not allow product " + a + " with code OTHER"},
	} {
		if code, body := post(c.id, c.v); code != http.StatusUnprocessableEntity || !strings.Contains(body, c.want) {
			t.Errorf("%v answered %d %s, want 422 %q", c.v, code, body, c.want)
		}
	}
	if code, body := post(b, form("", "", "DEMO")); code != http.StatusOK {
		t.Errorf("a disabled save with no connection answered %d %s", code, body)
	}
	if code, body := post(a, form("on", "acme", "demo")); code != http.StatusOK {
		t.Errorf("an allowed binding answered %d %s", code, body)
	}

	// An entry of an unknown kind is dropped by the next save.
	mem := NewMemStore(1)
	mem.mu.Lock()
	mem.masterPtr(a).ThirdParty = []ThirdPartyLink{{Kind: "legacy-kind", Enabled: true, ProductCode: "DEMO"}}
	mem.mu.Unlock()
	if res, err := mem.SetThirdParty(ctx, a, ThirdPartyLink{Kind: ThirdPartyTaskTracker, ProductCode: "DEMO"}, testEmail); err != nil ||
		len(res.Master.ThirdParty) != 1 || res.Master.ThirdParty[0].Kind != ThirdPartyTaskTracker {
		t.Errorf("the save kept an unknown kind: %+v %v", res.Master, err)
	}
	// An enabled entry with no connection is never ready.
	m, _ := mem.Master(ctx, a)
	m.ThirdParty = []ThirdPartyLink{{Kind: ThirdPartyTaskTracker, Enabled: true, ProductCode: "DEMO"}}
	t.Setenv("GAOS_PR_TEMPLATE_PRODUCTS", a)
	if _, _, ok := srv.tracker.ready(m); ok {
		t.Error("an entry with no connection was ready")
	}
}
