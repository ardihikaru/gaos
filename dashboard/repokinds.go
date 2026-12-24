package main

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
)

// Repository kinds (D-103 §2, docs/designs/release-b-e2e-kinds-merge-unit-tests.md).
//
// A product repository may be "be" (backend only: a run of every case runs API
// and GraphQL cases; a create writes an API spec) or "fullstack" (a run runs
// every case; a create writes a browser spec), or "fe" (frontend only, D-143: its
// pull requests always go to the frontend reviewer; the QA tool sees "fullstack"),
// or "automation" (an automation suite, D-166: its pull requests always go to the
// automation reviewer; no label, as no kind).
// No entry means no kind: no label, nothing sent.

const (
	RepoKindBE        = "be"
	RepoKindFE        = "fe"
	RepoKindFullstack = "fullstack"
	RepoKindAuto      = "automation"
)

// repoKindOK is a value a kind may take ("" deletes it).
func repoKindOK(v string) bool {
	return v == RepoKindBE || v == RepoKindFE || v == RepoKindFullstack || v == RepoKindAuto
}

// kindDirRefusal is why a repository with an automation directory cannot take the kind automation (D-166).
func kindDirRefusal(repo string) string {
	return repo + " has an automation directory, so it also holds application code. Choose another kind."
}

// repoKindFor is the kind of owner/repo on a product, or "".
func repoKindFor(m Master, owner, repo string) string {
	return m.RepoKinds[strings.ToLower(owner+"/"+repo)]
}

// withRepoKind adds the deployed repository's kind label to a staging run spec
// (D-103 §2.2). pr.opened automation cards and API runs never carry one.
func withRepoKind(m Master, ev PREvent, specs []prCardSpec) []prCardSpec {
	if ev.Type != prTypeStaging {
		return specs
	}
	k := repoKindFor(m, ev.Org, ev.Repo)
	if k == "" || k == RepoKindAuto { // D-166: no label, every case runs
		return specs
	}
	if k == RepoKindFE {
		k = RepoKindFullstack // D-143: the label vocabulary, and the QA tool's contract, stay closed
	}
	out := make([]prCardSpec, len(specs))
	for i, s := range specs {
		s.Labels = append(append([]string(nil), s.Labels...), labelFamilyE2EKind+":"+k)
		out[i] = s
	}
	return out
}

// SetRepoKinds replaces a product's kinds and sets its two Release B switches.
// A key must be one of the product's repositories and a value be|fe|fullstack|automation.
// A repository with an automation directory cannot newly take automation; one that already
// has it keeps it, so a directory added later does not block the save of the other rows.
// Assignment is untouched.
func (s *MemStore) SetRepoKinds(ctx context.Context, productID string, kinds map[string]string, staging, autoMerge bool, actor string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.masterPtr(productID)
	if m == nil {
		return Result{}, ErrNotFound
	}
	owned := map[string]bool{}
	for _, r := range m.Repos {
		owned[strings.ToLower(r)] = true
	}
	next := map[string]string{}
	for k, v := range kinds {
		k = strings.ToLower(strings.TrimSpace(k))
		switch {
		case v == "":
			continue
		case !owned[k]:
			return Result{}, reject("not a repository of this product: " + k)
		case !repoKindOK(v):
			return Result{}, reject("a repository kind is be, fe, fullstack or automation")
		case v == RepoKindAuto && m.RepoKinds[k] != v && automationDir(m.AutoFix, k) != "":
			return Result{}, reject(kindDirRefusal(k))
		}
		next[k] = v
	}
	if len(next) == 0 {
		next = nil
	}
	m.RepoKinds, m.StagingCreates, m.AutoMergeSpecs = next, staging, autoMerge
	alias := actorAlias(actor)
	ev := s.emit(RecordUpdated, productID, s.productName(productID)+": repository kinds by "+alias+": "+
		repoKindsText(next)+"; staging creates "+onOff(staging)+"; spec auto-merge "+onOff(autoMerge),
		KindInfo, EventPayload{Actor: alias, Rule: "repo-kinds"})
	c := m.Clone()
	return Result{Master: &c, NewEvents: []Event{ev}, Toast: "Repository kinds saved."}, nil
}

func repoKindsText(k map[string]string) string {
	if len(k) == 0 {
		return "none"
	}
	keys := make([]string, 0, len(k))
	for r := range k {
		keys = append(keys, r)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, r := range keys {
		parts[i] = r + "=" + k[r]
	}
	return strings.Join(parts, " ")
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// specAutoMergeAllowed is the rule GAOS answers the QA tool with (D-103 §4.1):
// the product turned it on and its band is working or complete.
func specAutoMergeAllowed(m Master) bool {
	if !m.AutoMergeSpecs {
		return false
	}
	b := ReadinessBand(m.ReadinessScore())
	return b == "working" || b == "complete"
}

// kindWord is the operator-facing name of a kind (D-140): the words of the select and the guide.
func kindWord(kind string) string {
	switch kind {
	case RepoKindBE:
		return "Backend only"
	case RepoKindFE:
		return "Frontend only"
	case RepoKindFullstack:
		return "Frontend and backend"
	case RepoKindAuto:
		return "Automation only"
	}
	return "No kind"
}

// kindSlug is the id fragment of a repository's kind select: the entry lower-cased, every character
// outside a-z0-9 replaced by "-". It derives from the entry, never from its row, so focus follows the
// repository when a row above is unlinked.
func kindSlug(entry string) string {
	b := []byte(strings.ToLower(strings.TrimSpace(entry)))
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			b[i] = '-'
		}
	}
	return string(b)
}

// SetRepoKind sets or clears the kind of ONE repository of a product (D-140), leaving every other kind
// and both Release B switches as they are. An entry the product does not list is a 404 refusal and a
// kind that is not be, fe, fullstack, automation or "" a 422 refusal, as SetRepoCheck refuses an unlinked
// entry (ErrNotFound alone would read "No such product."). So is automation for a repository with an
// automation directory (D-166). A kind equal to the stored one writes nothing and
// emits nothing: the result carries the master and no event.
func (s *MemStore) SetRepoKind(ctx context.Context, productID, entry, kind, actor string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.masterPtr(productID)
	if m == nil {
		return Result{}, ErrNotFound
	}
	i := indexFold(m.Repos, cleanEntry(entry))
	if i < 0 {
		return Result{}, repoRefusal{http.StatusNotFound, "Not linked: " + cleanEntry(entry) + "."}
	}
	if kind != "" && !repoKindOK(kind) {
		return Result{}, repoRefusal{http.StatusUnprocessableEntity, "A repository kind is be, fe, fullstack or automation."}
	}
	stored := strings.TrimSpace(m.Repos[i])
	key := strings.ToLower(stored)
	prev := m.RepoKinds[key]
	if prev == kind {
		c := m.Clone()
		return Result{Master: &c}, nil
	}
	if kind == RepoKindAuto && automationDir(m.AutoFix, stored) != "" {
		return Result{}, repoRefusal{http.StatusUnprocessableEntity, kindDirRefusal(stored)}
	}
	next := map[string]string{}
	for k, v := range m.RepoKinds {
		next[k] = v
	}
	if kind == "" {
		delete(next, key)
	} else {
		next[key] = kind
	}
	if len(next) == 0 {
		next = nil
	}
	m.RepoKinds = next
	alias := actorAlias(actor)
	ev := s.emit(RecordUpdated, productID, s.productName(productID)+": kind of "+stored+" "+
		strings.ToLower(kindWord(prev))+" → "+strings.ToLower(kindWord(kind))+" by "+alias,
		KindInfo, EventPayload{Actor: alias, Rule: "repo-kind"})
	c := m.Clone()
	return Result{Master: &c, NewEvents: []Event{ev}}, nil
}

// KindGuide is what the running instance can do with each coding-policy catalog (D-140 §2.3). "Available"
// means the integration is set up; a catalog that is empty or TBD still yields no policy for a repository.
type KindGuide struct {
	Backend, Frontend, Automation bool
}

// kindGuideOf reads the server's coding-policy client with the predicate Fetch uses (a nil client or a
// kind with no URL offers nothing). It carries booleans only: never a URL or token.
func kindGuideOf(c *codingPolicyClient) KindGuide {
	return KindGuide{Backend: c.kindEnabled(policyKindBE), Frontend: c.kindEnabled(policyKindFE), Automation: c.kindEnabled(policyKindAuto)}
}

// kindToast is the sentence a kind change answers with (D-140 §2.2), composed in one place so the
// words match the guide. prev is the kind before, firstBE says the change gives the product its first
// Backend-only repository while it has Frontend-and-backend ones, shared says another product also
// lists the repository.
func kindToast(repo, prev, kind string, g KindGuide, firstBE, shared bool) string {
	if prev == kind {
		return repo + " is already " + strings.ToLower(kindWord(kind)) + "."
	}
	var t string
	switch kind {
	case RepoKindBE:
		t = repo + ": Backend only. Its pull requests go to the backend reviewer"
		if g.Backend {
			t += " with the backend coding policy."
		} else {
			t += "; this instance has no coding policy to attach."
		}
		t += " Its staging runs cover the API and GraphQL cases when the QA tool supports kinds."
		if firstBE {
			t += " Frontend-and-backend repositories of this product stop creating API specs."
		}
	case RepoKindFE:
		t = repo + ": Frontend only. Its pull requests go to the frontend reviewer"
		if g.Frontend {
			t += " with the frontend coding policy."
		} else {
			t += "; this instance has no frontend coding policy to attach."
		}
		t += " Its staging runs cover every case and may write browser specs."
	case RepoKindFullstack:
		t = repo + ": Frontend and backend. Its reviewer is chosen from the changed files. Its staging runs cover every case and may write browser specs."
	case RepoKindAuto:
		t = repo + ": Automation only. Its pull requests go to the automation reviewer"
		if g.Automation {
			t += " with the automation coding policy."
		} else {
			t += "; this instance has no automation coding policy to attach."
		}
		t += " Its staging runs cover every case."
	default:
		t = repo + ": No kind. Its reviewer is chosen from the changed files, with no backend coding policy. Its staging runs cover every case."
	}
	if prev == RepoKindBE {
		t += " It no longer gets the backend reviewer or the backend coding policy."
	}
	if prev == RepoKindFE {
		t += " It no longer always gets the frontend reviewer."
	}
	if prev == RepoKindAuto {
		t += " It no longer always gets the automation reviewer."
	}
	if shared {
		t += " Only the first product that lists it gets its events."
	}
	return t
}

// policyGuide is the instance's coding-policy state for the guide: booleans from the server's PR flow
// (nil in tests that build no flow, which offers nothing).
func (s *server) policyGuide() KindGuide {
	if s.flow == nil {
		return KindGuide{}
	}
	return kindGuideOf(s.flow.policy)
}

// repoKind is action=kind of POST /products/{id}/repos (D-140 §2.2): an auto-fix admin sets or clears
// the kind of one linked repository. It makes no forge call and spends none of the link window, so it
// runs before repoLinkAllowed and the review-token checks. The toast is composed here, where the policy
// client is known, and the store returns none.
func (s *server) repoKind(w http.ResponseWriter, r *http.Request, ss session, id string, m Master, shown, tab string, refuse func(int, string)) {
	i := indexFold(m.Repos, shown)
	if i < 0 {
		refuse(http.StatusNotFound, "Not linked: "+shown+".")
		return
	}
	stored := strings.TrimSpace(m.Repos[i])
	prev := m.RepoKinds[strings.ToLower(stored)]
	kind := r.PostFormValue("kind") // verbatim: "FULLSTACK " is refused, not corrected
	res, err := s.mut(r).SetRepoKind(r.Context(), id, stored, kind, ss.Email)
	if err != nil {
		var rr repoRefusal
		switch {
		case errors.As(err, &rr):
			refuse(rr.Status, rr.Msg)
		case errors.Is(err, ErrNotFound):
			refuse(http.StatusNotFound, "No such product.")
		default:
			s.fail(w, r, err)
		}
		return
	}
	hasBE, hasFull := false, false
	for k, v := range m.RepoKinds {
		hasBE = hasBE || (v == RepoKindBE && k != strings.ToLower(stored))
		hasFull = hasFull || (v == RepoKindFullstack && k != strings.ToLower(stored))
	}
	firstBE := kind == RepoKindBE && prev != RepoKindBE && !hasBE && hasFull
	shared := false
	if masters, err := s.store.Masters(r.Context()); err == nil {
		for _, o := range masters {
			shared = shared || (o.ID != id && indexFold(o.Repos, stored) >= 0)
		}
	}
	if len(res.NewEvents) == 0 {
		// The store found the kind already set (a concurrent change): nothing changed, so say so.
		prev, firstBE = kind, false
	}
	res.Toast = kindToast(stored, prev, kind, s.policyGuide(), firstBE, shared)
	s.renderBOAfter(w, r, res, id, tab)
}

// repoKindViews is the kind of each linked entry of a product keyed by the entry as stored in
// Master.Repos, so the template's index finds it whatever the entry's case (D-140).
func repoKindViews(m Master) map[string]string {
	out := make(map[string]string, len(m.Repos))
	for _, r := range m.Repos {
		out[r] = m.RepoKinds[strings.ToLower(strings.TrimSpace(r))]
	}
	return out
}
