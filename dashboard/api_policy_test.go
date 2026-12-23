package main

import (
	"encoding/json"
	"html"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Policy events (api_policy.go): the tracker card an outside policy catalog opens per change.
// Names, ids and tokens are fixtures.

func policyBody(ext string, extra ...string) string {
	pid := ext[:strings.Index(ext, ":")]
	b := `{"externalId":"` + ext + `","policyId":"` + pid + `","violationSeverity":"high",` +
		`"verifiers":[{"displayName":"Reviewer A","role":"Lead"}],"editedBy":{"displayName":"Editor B","role":"Head"},` +
		`"editedAtWib":"2026-12-17 14:00 WIB","docsUrl":"https://docs.example.test/kebijakan-golang/konvensi-umum-go.html#go-209"`
	for i := 0; i+1 < len(extra); i += 2 {
		b += `,"` + extra[i] + `":` + extra[i+1]
	}
	return b + "}"
}

func policyOut(t *testing.T, body string) apiPolicyOut {
	t.Helper()
	var o apiPolicyOut
	if err := json.Unmarshal([]byte(body), &o); err != nil {
		t.Fatalf("an answer that is not a policy event: %s", body)
	}
	return o
}

func TestPolicyEventPlanReplayAndView(t *testing.T) {
	srv, st, _ := tasksFixture(t, openPR())
	path := "/v1/products/p-1/policy-events"
	rec := call(t, srv, "POST", path, tokTasks, policyBody("GO-209:3"))
	if rec.Code != 201 {
		t.Fatalf("the first event answered %d %s, want 201", rec.Code, rec.Body)
	}
	first := policyOut(t, rec.Body.String())
	if !first.Created || first.Column != "backlog" || first.Status != StatusPending || first.UpdatedAt == 0 {
		t.Errorf("a new policy card is created in the backlog with a time, got %+v", first)
	}
	card, err := st.APICardGet(t.Context(), "p-1", first.TaskID, "", "plat")
	if err != nil || !hasLabel(card.Labels, LabelSourcePolicy) || !hasLabel(card.Labels, "severity:high") || !card.AutoDispatch {
		t.Errorf("the card must carry source:policy and severity:high and autodispatch (the policy-sync worker consumes it), got %+v err=%v", card, err)
	}
	rec = call(t, srv, "POST", path, tokTasks, policyBody("GO-209:3"))
	again := policyOut(t, rec.Body.String())
	if rec.Code != 200 || again.Created || again.TaskID != first.TaskID {
		t.Errorf("a replay answered %d %+v, want 200 created:false for %s", rec.Code, again, first.TaskID)
	}
	rec = call(t, srv, "POST", path, tokTasks, policyBody("GO-209:4"))
	if next := policyOut(t, rec.Body.String()); rec.Code != 201 || next.TaskID == first.TaskID {
		t.Errorf("a new revision is a new card, got %d %+v", rec.Code, next)
	}
	rec = call(t, srv, "GET", path+"/GO-209:3", tokTasks, "")
	got := policyOut(t, rec.Body.String())
	if rec.Code != 200 || got.TaskID != first.TaskID || got.Created {
		t.Fatalf("GET answered %d %s", rec.Code, rec.Body)
	}
	// The link is signed for this card, opens signed-out, and says when it last changed.
	if !strings.HasPrefix(got.ViewURL, "/app/ro/v1.") {
		t.Fatalf("viewUrl = %q, want a /app/ro/ link", got.ViewURL)
	}
	tok := strings.TrimPrefix(got.ViewURL, "/app/ro/")
	key, _ := srv.readonlyKey()
	p, err := verifyROToken(key, tok, time.Now().UTC())
	if err != nil || p.Kind != "task" || p.TargetID != first.TaskID || p.ProductID != "p-1" {
		t.Fatalf("the link must verify for the card, got %+v err=%v", p, err)
	}
	vw := httptest.NewRecorder()
	srv.routes().ServeHTTP(vw, httptest.NewRequest("GET", "/ro/"+tok, nil))
	body := html.UnescapeString(vw.Body.String())
	if vw.Code != 200 || !strings.Contains(body, "Terakhir diperbarui") || !strings.Contains(body, "+07:00") ||
		!strings.Contains(body, "Kebijakan GO-209") {
		t.Errorf("the read-only page must show the card and its time, got %d", vw.Code)
	}
}

func TestPolicyEventRefusals(t *testing.T) {
	srv, _, _ := tasksFixture(t, openPR())
	path := "/v1/products/p-1/policy-events"
	for _, c := range []struct {
		name, tok, path, body string
		want                  int
	}{
		{"no token", "", path, policyBody("GO-209:3"), 401},
		{"inbox-only client", tokInbox, path, policyBody("GO-209:3"), 403},
		{"admin token", tokAdmin, path, policyBody("GO-209:3"), 403},
		{"unlisted product", tokTasks, "/v1/products/p-2/policy-events", policyBody("GO-209:3"), 403},
		{"bad policy id", tokTasks, path, strings.Replace(policyBody("GO-209:3"), `"policyId":"GO-209"`, `"policyId":"X-1"`, 1), 422},
		{"id not in externalId", tokTasks, path, strings.Replace(policyBody("GO-209:3"), `"policyId":"GO-209"`, `"policyId":"GO-210"`, 1), 422},
		{"bad severity", tokTasks, path, strings.Replace(policyBody("GO-209:3"), `"high"`, `"severe"`, 1), 422},
		{"bad docs url", tokTasks, path, strings.Replace(policyBody("GO-209:3"), `https://docs`, `javascript://docs`, 1), 422},
		{"externalId with a slash", tokTasks, path, policyBody("GO-209:3/x"), 422},
		{"unknown field", tokTasks, path, policyBody("GO-209:3", "extra", `"x"`), 400},
	} {
		if rec := call(t, srv, "POST", c.path, c.tok, c.body); rec.Code != c.want && !(c.name == "unlisted product" && rec.Code == 404) {
			t.Errorf("%s answered %d %s, want %d", c.name, rec.Code, rec.Body, c.want)
		}
	}
	call(t, srv, "POST", path, tokTasks, policyBody("GO-209:3"))
	for _, c := range []struct{ name, tok string }{{"another client", tokTasks2}, {"the admin token", tokAdmin}, {"an inbox client", tokInbox}} {
		if rec := call(t, srv, "GET", path+"/GO-209:3", c.tok, ""); rec.Code != 404 && rec.Code != 403 {
			t.Errorf("GET by %s answered %d %s, want 404 or 403", c.name, rec.Code, rec.Body)
		}
	}
	if rec := call(t, srv, "GET", path+"/GO-209:9", tokTasks, ""); rec.Code != 404 {
		t.Errorf("GET of an unknown event answered %d, want 404", rec.Code)
	}
}

func TestPolicyCardIsNeverDispatchedAndSkipsPRCaps(t *testing.T) {
	t.Setenv("GAOS_API_MAX_OPEN", "1")
	t.Setenv("GAOS_API_POLICY_DAILY", "2")
	srv, st, _ := tasksFixture(t, openPR())
	if labelsAllowDispatch([]string{LabelSourceAPI, LabelSourcePolicy}) {
		t.Fatalf("a source:policy card must never be dispatchable")
	}
	path := "/v1/products/p-1/policy-events"
	for _, ext := range []string{"GO-209:1", "GO-209:2"} {
		if rec := call(t, srv, "POST", path, tokTasks, policyBody(ext)); rec.Code != 201 {
			t.Fatalf("%s answered %d %s: policy cards must not count against GAOS_API_MAX_OPEN", ext, rec.Code, rec.Body)
		}
	}
	if rec := call(t, srv, "POST", path, tokTasks, policyBody("GO-209:3")); rec.Code != 409 || errCode(rec.Body.String()) != "daily-cap" {
		t.Errorf("the third event answered %d %s, want 409 daily-cap", rec.Code, rec.Body)
	}
	// And a PR review still plans: the policy cards use none of its open or daily room.
	if rec := call(t, srv, "POST", "/v1/products/p-1/tasks", tokTasks, taskBody(APIKindPRReview, "r1", "loop/laundry-api#5")); rec.Code != 201 {
		t.Errorf("a PR review answered %d %s after two policy cards, want 201", rec.Code, rec.Body)
	}
	for _, task := range st.tasks {
		if hasLabel(task.Labels, LabelSourcePolicy) && (!task.AutoDispatch || task.APIOwner != "plat") {
			t.Errorf("policy card %s: autodispatch=%v (want true) owner=%q", task.ID, task.AutoDispatch, task.APIOwner)
		}
	}
}
