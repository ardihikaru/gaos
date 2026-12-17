package main

// Policy events: an outside platform that owns a policy catalog tells GAOS that a policy changed,
// and follows the change on the board.
//
//	POST /v1/products/{id}/policy-events                 plan one card, answer its state
//	GET  /v1/products/{id}/policy-events/{externalId}    read it again
//
// The card is a tracker: it sits on wf-pr-<product> like every API card, carries source:policy,
// and is never handed to an agent (labelsAllowDispatch). A person moves it along the board. The
// answer carries a read-only link (readonly_link.go, kind task) minted on every call, so a stale
// link is never what the client stores.

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	apiPolicyMaxBody = 16 << 10
	// jobPolicySync names the card's job in its spec; it is never a dispatchable job.
	jobPolicySync = "policy-sync"
	// policyKeyPrefix starts the card's dedup key: policy:<client>/<externalId>.
	policyKeyPrefix = "policy:"
)

var (
	// policy externalIds are <policy id>:<revision>, which the PR kinds' pattern refuses (":").
	policyExternalIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)
	policyIDPattern         = regexp.MustCompile(`^GO-[0-9]{3}$`)
)

// apiPolicyPerson is a name and a role, nothing that identifies an account.
type apiPolicyPerson struct {
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
}

// apiPolicyBody is POST /v1/products/{id}/policy-events.
type apiPolicyBody struct {
	ExternalID        string            `json:"externalId"`
	PolicyID          string            `json:"policyId"`
	ViolationSeverity string            `json:"violationSeverity"`
	Verifiers         []apiPolicyPerson `json:"verifiers"`
	EditedBy          apiPolicyPerson   `json:"editedBy"`
	EditedAtWIB       string            `json:"editedAtWib"`
	DocsURL           string            `json:"docsUrl"`
}

// apiPolicyOut is the answer of both routes.
type apiPolicyOut struct {
	TaskID    string `json:"taskId"`
	Created   bool   `json:"created"`
	Status    string `json:"status"`
	Column    string `json:"column"`
	UpdatedAt int64  `json:"updatedAt"`
	ViewURL   string `json:"viewUrl"`
}

// PolicyEventIn is one validated policy event.
type PolicyEventIn struct {
	Client, ExternalID, PolicyID, Severity string
}

func apiPolicyDaily() int { return envPosInt("GAOS_API_POLICY_DAILY", 100) }

func validatePolicyBody(b apiPolicyBody, client string) (PolicyEventIn, error) {
	bad := func(reason string) (PolicyEventIn, error) {
		return PolicyEventIn{}, refuse(422, "invalid-field", reason)
	}
	if !policyExternalIDPattern.MatchString(b.ExternalID) {
		return bad("externalId is 1 to 64 of A-Z a-z 0-9 . _ : - and starts with a letter or a digit")
	}
	if !policyIDPattern.MatchString(b.PolicyID) {
		return bad("policyId is GO- and three digits")
	}
	if !strings.HasPrefix(b.ExternalID, b.PolicyID+":") {
		return bad("externalId is <policyId>:<revision>")
	}
	switch b.ViolationSeverity {
	case "critical", "high", "medium", "low":
	default:
		return bad("violationSeverity is critical, high, medium or low")
	}
	if len(b.Verifiers) > 20 {
		return bad("verifiers holds at most 20 entries")
	}
	for _, p := range append(append([]apiPolicyPerson(nil), b.Verifiers...), b.EditedBy) {
		if len(p.DisplayName) > 120 || len(p.Role) > 60 {
			return bad("a displayName is at most 120 characters and a role 60")
		}
	}
	if len(b.EditedAtWIB) > 40 {
		return bad("editedAtWib is at most 40 characters")
	}
	if b.DocsURL != "" {
		u, err := url.Parse(b.DocsURL)
		if err != nil || len(b.DocsURL) > 300 || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return bad("docsUrl is an http(s) URL of at most 300 characters")
		}
	}
	return PolicyEventIn{Client: client, ExternalID: b.ExternalID, PolicyID: b.PolicyID, Severity: b.ViolationSeverity}, nil
}

func policyCardKey(client, externalID string) string {
	return policyKeyPrefix + client + "/" + externalID
}

// policyCardLocked finds the client's card for externalId on a product.
func (s *MemStore) policyCardLocked(productID, externalID, client string) *TaskRecord {
	ref := client + ":" + externalID
	for i := range s.tasks {
		t := &s.tasks[i]
		if t.DeskID != productID || !hasLabel(t.Labels, LabelSourcePolicy) {
			continue
		}
		for _, r := range t.APIRefs {
			if r == ref {
				return t
			}
		}
	}
	return nil
}

// PlanPolicyCard plans the tracker card of one policy event, or returns the client's existing
// one (created is false). Policy cards are exempt from the PR flow's caps (they never finish on
// their own); GAOS_API_POLICY_DAILY bounds how many a client opens in a UTC day.
func (s *MemStore) PlanPolicyCard(ctx context.Context, productID string, in PolicyEventIn, now int64) (TaskRecord, bool, Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.masterPtr(productID)
	idx := s.deskIdxByID(productID)
	if m == nil || idx < 0 {
		return TaskRecord{}, false, Result{}, ErrNotFound
	}
	if t := s.policyCardLocked(productID, in.ExternalID, in.Client); t != nil {
		return t.Clone(), false, Result{}, nil
	}
	today := 0
	for i := range s.tasks {
		x := &s.tasks[i]
		if x.DeskID == productID && x.APIOwner == in.Client && hasLabel(x.Labels, LabelSourcePolicy) && utcDay(x.APIAt) == utcDay(now) {
			today++
		}
	}
	if today >= apiPolicyDaily() {
		return TaskRecord{}, false, Result{}, refuse(409, "daily-cap", fmt.Sprintf("this client opened %d policy cards today (GAOS_API_POLICY_DAILY)", today))
	}
	title := "Kebijakan " + in.PolicyID + ": sinkronisasi perubahan"
	spec := prCardSpec{Job: jobPolicySync, Role: "planner", Title: title,
		Labels: []string{LabelSourceAPI, LabelSourcePolicy, "severity:" + in.Severity}}
	item := cardItem{Key: policyCardKey(in.Client, in.ExternalID),
		ID:    prWorkflowID(productID) + "-policy-" + sanitizeIDPart(in.ExternalID),
		Title: title, Spec: spec, Owner: in.Client, Ref: in.Client + ":" + in.ExternalID, At: now}
	planned, _, events := s.planCardsLocked(m, s.desks[idx], []cardItem{item}, "1 policy card planned by the API")
	if len(planned) == 0 {
		return TaskRecord{}, false, Result{}, refuse(409, "skipped", "the card could not be planned")
	}
	c := m.Clone()
	card := s.taskByIDLocked(planned[0]).Clone()
	return card, true, Result{Master: &c, NewEvents: events, Floor: s.floor()}, nil
}

// PolicyCardGet answers the client's card and when it last changed (unix seconds).
func (s *MemStore) PolicyCardGet(ctx context.Context, productID, externalID, client string) (TaskRecord, int64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t := s.policyCardLocked(productID, externalID, client)
	if t == nil {
		return TaskRecord{}, 0, ErrNotFound
	}
	at := s.lastChangesLocked([]*TaskRecord{t})[t.ID].At
	if at == 0 {
		at = t.APIAt
	}
	return t.Clone(), at, nil
}

// policyViewURL mints the read-only link of a card; "" when the signing key is not configured.
func (s *server) policyViewURL(productID, taskID string) string {
	key, ok := s.readonlyKey()
	if !ok {
		return ""
	}
	tok, err := signROToken(key, roTokenPayload{ProductID: productID, Kind: "task", TargetID: taskID,
		Exp: time.Now().UTC().Add(roMaxTTL * time.Hour).Unix()})
	if err != nil {
		return ""
	}
	return s.roPublicBase() + "/ro/" + tok
}

func (s *server) policyAnswer(productID string, t TaskRecord, created bool, at int64) apiPolicyOut {
	return apiPolicyOut{TaskID: t.ID, Created: created, Status: t.Status, Column: strings.ToLower(columnOf(t.Status)),
		UpdatedAt: at, ViewURL: s.policyViewURL(productID, t.ID)}
}

// apiPolicyCreate is POST /v1/products/{id}/policy-events.
func (s *server) apiPolicyCreate(w http.ResponseWriter, r *http.Request) {
	id, cl, scope, ok := s.apiTaskGate(w, r, true)
	if !ok {
		return
	}
	release, ok := s.beginWrite(w, scope, cl)
	if !ok {
		return
	}
	defer release()
	var b apiPolicyBody
	if !apiDecodeLimit(w, r, &b, apiPolicyMaxBody) {
		return
	}
	in, err := validatePolicyBody(b, cl.Name)
	if err != nil {
		apiCardFail(w, err)
		return
	}
	t, created, _, err := s.store.PlanPolicyCard(r.Context(), id, in, nowUnix())
	if err != nil {
		apiCardFail(w, err)
		return
	}
	_, at, err := s.store.PolicyCardGet(r.Context(), id, in.ExternalID, cl.Name)
	if err != nil {
		apiCardFail(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	apiJSON(w, status, s.policyAnswer(id, t, created, at))
}

// apiPolicyGet is GET /v1/products/{id}/policy-events/{externalId}.
func (s *server) apiPolicyGet(w http.ResponseWriter, r *http.Request) {
	id, cl, _, ok := s.apiTaskGate(w, r, false)
	if !ok {
		return
	}
	ext := r.PathValue("externalId")
	if cl == nil || !policyExternalIDPattern.MatchString(ext) {
		apiErr(w, http.StatusNotFound, "not-found", "no such policy event")
		return
	}
	t, at, err := s.store.PolicyCardGet(r.Context(), id, ext, cl.Name)
	if err != nil {
		apiCardFail(w, err)
		return
	}
	apiJSON(w, http.StatusOK, s.policyAnswer(id, t, false, at))
}
