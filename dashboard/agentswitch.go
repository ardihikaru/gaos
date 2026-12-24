package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
)

// The agents' switches (D-151, docs/designs/agent-switches.md): auto-fix and the unit-test
// creator, per product, both off until an auto-fix admin turns them on.
//
// Auto-fix is AutoFix.Enabled, which every automatic path of it already reads. The unit-test
// creator is Master.UnitTestAgent, read where its card is planned and where GAOS starts it.

const (
	agentAutoFix  = "autofix"
	agentUnitTest = "unit-test"

	// RuleUnitTestAgent names the creator's switch on its event and on the cards it cancels.
	RuleUnitTestAgent = "unit-test-agent"
	// skippedUnitCreator is Result.Skipped's word when a merge planned no unit-test card because
	// the creator is off.
	skippedUnitCreator = "unit-test-off"
	// skippedUnitTarget says that the creator may not write in the repository (D-169).
	skippedUnitTarget = "unit-test-no-target"
	// BlockAutoFixOff ends a fixer's card whose reply arrived after auto-fix was switched off.
	BlockAutoFixOff = "autofix-off"
	// whyAutoFixOff is fixEligible's answer for the same.
	whyAutoFixOff = "auto-fix is off"

	switchResetReason = "enabled=false reset=v0.111.0"
)

var (
	errAgentSwitchAdmin = errors.New("only an auto-fix admin may switch an agent")
)

// errUnitOff refuses a unit-test request of the tasks API where the creator may not work.
func errUnitOff(why string) error { return refuse(http.StatusConflict, "agent-off", why) }

// isUnitTestCard reports a card of the pull-request flow's unit-test job, never one a person wrote
// with that role.
func isUnitTestCard(t *TaskRecord) bool {
	return t.DedupKey != "" && keyJob(t.DedupKey) == prJobUnitTest
}

// unitCreatorHoldsLocked reports a unit-test card GAOS must not start: its creator is off. s.mu is held.
func (s *MemStore) unitCreatorHoldsLocked(t *TaskRecord) bool {
	if !isUnitTestCard(t) {
		return false
	}
	m := s.masterPtr(t.DeskID)
	return m == nil || !m.UnitTestAgent
}

// cancelUnitCardsLocked cancels a product's unit-test cards that wait: left alone they would hold
// the card cap the reviews need (BR-74).
func (s *MemStore) cancelUnitCardsLocked(productID string) []Event {
	var evs []Event
	for i := range s.tasks {
		t := &s.tasks[i]
		if t.DeskID != productID || !isUnitTestCard(t) {
			continue
		}
		switch t.Status {
		case StatusPending, StatusReady, StatusBlocked:
			if e, ok := s.moveTaskLocked(t.ID, StatusCanceled, RuleUnitTestAgent); ok {
				evs = append(evs, e)
			}
		}
	}
	return evs
}

// ---------------------------------------------------------------- the one-time reset

// switchResetLocked is the reset of a product last saved before the switches existed. The load
// already turned auto-fix off; this records it, once (BR-02). On any other product it does nothing.
func (s *MemStore) switchResetLocked(m *Master) []Event {
	if !m.SwitchReset {
		return nil
	}
	wasOn := m.SwitchResetWasOn
	m.SwitchReset, m.SwitchResetWasOn = false, false
	evs := s.cancelUnitCardsLocked(m.ID)
	if wasOn {
		evs = append(evs, s.defectEventLocked(AutoFixConfigured, m.ID, "auto-fix switched off by the release that added its switch",
			KindInfo, EventPayload{Actor: "gaos", Rule: "autofix-config", Reason: switchResetReason}))
	}
	return evs
}

func (s *MemStore) resetAgentSwitch(productID string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.masterPtr(productID)
	if m == nil || !m.SwitchReset {
		return Result{}, nil
	}
	evs := s.switchResetLocked(m)
	c := m.Clone()
	return Result{Master: &c, NewEvents: evs}, nil
}

// resetAgentSwitches stores the reset of every product that needs it, at boot, before any other
// write. A product whose write fails keeps its mark: it is saved without the property, so the next
// boot tries again, and auto-fix is off meanwhile.
func (s *ArcadeStore) resetAgentSwitches(ctx context.Context) {
	type todo struct {
		id    string
		wasOn bool
	}
	var ids []todo
	s.proj.mu.RLock()
	for i := range s.proj.masters {
		if m := &s.proj.masters[i]; m.SwitchReset {
			ids = append(ids, todo{m.ID, m.SwitchResetWasOn})
		}
	}
	s.proj.mu.RUnlock()
	for _, p := range ids {
		if _, err := s.mutateDurable(ctx, func() (Result, error) { return s.proj.resetAgentSwitch(p.id) }); err != nil {
			s.proj.mu.Lock()
			if m := s.proj.masterPtr(p.id); m != nil {
				m.SwitchReset, m.SwitchResetWasOn = true, p.wasOn
			}
			s.proj.mu.Unlock()
			log.Printf("agent switches: the reset of %s is not stored (%v); auto-fix is off and the next boot tries again", p.id, err)
			continue
		}
		if p.wasOn {
			log.Printf("agent switches: auto-fix is off on %s until an admin turns it on", p.id)
		}
	}
}

// ---------------------------------------------------------------- the switches

// SetAutoFixEnabled turns auto-fix on or off and touches no other setting. On needs the
// preconditions of the stored settings. An equal value is written again and emits nothing, so a
// second "off" repairs a write the database refused.
func (s *MemStore) SetAutoFixEnabled(ctx context.Context, productID string, on bool, actor string, tokens forgeTokens) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.masterPtr(productID)
	if m == nil {
		return Result{}, ErrNotFound
	}
	a := m.AutoFix.Clone()
	a.Enabled = on
	if on {
		if err := validateAutoFix(a, tokens); err != nil {
			return Result{}, err
		}
	}
	evs := s.switchResetLocked(m)
	if m.AutoFix.Enabled != on {
		m.AutoFix = a
		evs = append(evs, s.autoFixEventLocked(productID, a, actor, tokens))
	}
	c := m.Clone()
	return Result{Master: &c, NewEvents: evs, Toast: fmt.Sprintf("Auto-fix is %s for %s.", onOff(on), s.productName(productID))}, nil
}

// SetAutoFixEnabled: off holds at once and its write may wait like any other; on is permission to
// act outside GAOS, so it needs the graph first.
func (s *ArcadeStore) SetAutoFixEnabled(ctx context.Context, productID string, on bool, actor string, tokens forgeTokens) (Result, error) {
	apply := func() (Result, error) { return s.proj.SetAutoFixEnabled(ctx, productID, on, actor, tokens) }
	if on {
		return s.mutateDurable(ctx, apply)
	}
	return s.mutate(ctx, apply)
}

func (readOnly) SetAutoFixEnabled(context.Context, string, bool, string, forgeTokens) (Result, error) {
	return Result{}, reject(replayRefusal)
}

// SetUnitTestAgent turns the unit-test creator on or off. Off cancels its waiting cards.
func (s *MemStore) SetUnitTestAgent(ctx context.Context, productID string, on bool, actor string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.masterPtr(productID)
	if m == nil {
		return Result{}, ErrNotFound
	}
	evs := s.switchResetLocked(m)
	name := s.productName(productID)
	if m.UnitTestAgent != on {
		m.UnitTestAgent = on
		alias := actorAlias(actor)
		evs = append(evs, s.emit(RecordUpdated, productID, fmt.Sprintf("%s: unit-test creator %s by %s", name, onOff(on), alias),
			KindInfo, EventPayload{Actor: alias, Rule: RuleUnitTestAgent}))
	}
	toast := fmt.Sprintf("Unit-test creator is %s for %s.", onOff(on), name)
	if !on {
		canceled := s.cancelUnitCardsLocked(productID)
		evs = append(evs, canceled...)
		if n := len(canceled); n > 0 {
			toast = fmt.Sprintf("Unit-test creator is off for %s; %d waiting card(s) canceled.", name, n)
		}
	}
	c := m.Clone()
	return Result{Master: &c, NewEvents: evs, Floor: s.floor(), Toast: toast}, nil
}

func (s *ArcadeStore) SetUnitTestAgent(ctx context.Context, productID string, on bool, actor string) (Result, error) {
	apply := func() (Result, error) { return s.proj.SetUnitTestAgent(ctx, productID, on, actor) }
	if on {
		return s.mutateDurable(ctx, apply)
	}
	return s.mutate(ctx, apply)
}

func (readOnly) SetUnitTestAgent(context.Context, string, bool, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}

// ---------------------------------------------------------------- the fixer

// switchedOff reads the switch again, right before a step that publishes. An unreadable product
// counts as off.
func (p *defectFixer) switchedOff(ctx context.Context, productID string) bool {
	af, err := p.st.AutoFixOf(ctx, productID)
	return err != nil || !af.Enabled
}

// endOff ends a fixer's card whose reply may not be published because auto-fix is off. A review
// fix or a revision closes its defect too, or its round would stay open and block the next one.
func (p *defectFixer) endOff(ctx context.Context, t TaskRecord, rec FixPR, d Defect) {
	if d.Kind == DefectKindReview {
		_, _ = p.st.CloseReviewDefect(ctx, d.ProductID, d.Key, BlockAutoFixOff)
	}
	p.block(ctx, t, rec, BlockAutoFixOff, whyAutoFixOff)
}

// ---------------------------------------------------------------- the route

// handleAgentSwitch is POST /products/{id}/agent-switch: agent (autofix, unit-test), on (1, 0) and,
// to turn auto-fix on, confirm=1.
func (s *server) handleAgentSwitch(w http.ResponseWriter, r *http.Request) {
	ss, ok := sessionOf(r)
	if !ok || ss.Email == "" {
		s.requireBO(w, r)
		return
	}
	if !autoFixAdmin(ss.Email) {
		s.failStatus(w, r, errAgentSwitchAdmin, http.StatusForbidden)
		return
	}
	st := s.mut(r)
	if _, replay := st.(readOnly); replay {
		s.failStatus(w, r, reject(replayRefusal), http.StatusConflict)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := r.ParseForm(); err != nil {
		s.failStatus(w, r, reject("The form could not be read."), http.StatusBadRequest)
		return
	}
	id, agent, v := r.PathValue("id"), r.PostFormValue("agent"), r.PostFormValue("on")
	on := v == "1"
	var res Result
	var err error
	switch {
	case v != "0" && v != "1":
		err = reject("The switch is on (1) or off (0).")
	case agent == agentUnitTest:
		res, err = st.SetUnitTestAgent(r.Context(), id, on, ss.Email)
	case agent != agentAutoFix:
		err = reject("The agent is autofix or unit-test.")
	case on && r.PostFormValue("confirm") != "1":
		err = reject("Confirm the repositories and the CI statement first.")
	default:
		res, err = st.SetAutoFixEnabled(r.Context(), id, on, ss.Email, s.writeTokens())
	}
	switch {
	case errors.Is(err, ErrNotFound):
		s.failStatus(w, r, errors.New("no such product"), http.StatusNotFound)
		return
	case errors.Is(err, ErrRejected):
		s.failStatus(w, r, err, http.StatusUnprocessableEntity)
		return
	case err != nil: // the graph did not take it
		s.failStatus(w, r, err, http.StatusServiceUnavailable)
		return
	}
	log.Printf("agent switch: %s on=%t for %s by %s", agent, on, id, actorHandle(ss.Email))
	if !wantsHTMX(r) {
		writeBoardJSON(w, http.StatusOK, map[string]string{"ok": res.Toast})
		return
	}
	s.renderBOView(w, r, res, "autofix")
}

// ---------------------------------------------------------------- the page

// AFAgentSwitch is one switch, its button and the sentence beside it.
type AFAgentSwitch struct {
	On, Admin                      bool
	Agent, Label, Product, PostURL string
	Why                            string
}

// AFAgents are one product's switches. Ready says auto-fix could be turned on; Repos, Globs and
// Base are what turning it on confirms.
type AFAgents struct {
	ProductID, Name, PostURL string
	AutoFix, UnitTest        AFAgentSwitch
	Ready                    bool
	Repos, Globs             []string
	Base                     string
	CIGitHub                 bool   // a target on GitHub: its CI statement is confirmed
	CIGitLab                 string // the GitLab CI statement, when a target needs it
}

func afAgents(pr Product, m Master, tokens forgeTokens, f AFFilter, admin bool) AFAgents {
	a := AFAgents{ProductID: pr.ID, Name: afLine(pr.Name, 80), PostURL: "products/" + url.PathEscape(pr.ID) + "/agent-switch",
		Ready: autoFixPreconditions(m.AutoFix, tokens) == nil, Base: afLine(m.AutoFix.BaseBranch, 120)}
	f.Open = ""
	if _, q, ok := strings.Cut(afHref(f), "?"); ok { // the page keeps its filter and section
		a.PostURL += "?" + q
	}
	gh, _, gl := autoFixForges(m.AutoFix)
	a.CIGitHub = gh
	if gl {
		a.CIGitLab = gitlabCIStatement
	}
	for _, r := range m.AutoFix.TargetRepos {
		a.Repos = append(a.Repos, afLine(r, 120))
	}
	for _, g := range m.AutoFix.AllowedGlobs {
		a.Globs = append(a.Globs, afLine(g, 120))
	}
	a.AutoFix = AFAgentSwitch{On: m.AutoFix.Enabled, Admin: admin, Agent: agentAutoFix, Label: "Auto-fix", Product: a.Name, PostURL: a.PostURL}
	a.UnitTest = AFAgentSwitch{On: m.UnitTestAgent, Admin: admin, Agent: agentUnitTest, Label: "Unit-test creator", Product: a.Name, PostURL: a.PostURL}
	switch off := afOffReason(m.AutoFix, tokens); {
	case a.AutoFix.On && a.Ready:
		a.AutoFix.Why = "Triages reported defects, drafts fixes and revises GAOS pull requests."
	case a.AutoFix.On:
		a.AutoFix.Why = "On, but it cannot work: " + off
	case a.Ready:
		a.AutoFix.Why = "Defects are recorded and wait. A person can still start a card on the board."
	default:
		a.AutoFix.Why = "Off. Before it can be switched on: " + off
	}
	switch {
	case !a.UnitTest.On:
		a.UnitTest.Why = "Merged pull requests get no unit-test card."
	case !roleRuns(m, "unit-test"):
		a.UnitTest.Why = "On, but no unit-test agent is assigned to this product, so no card is planned."
	case !m.AutoFix.Enabled:
		a.UnitTest.Why = "On, but it opens its draft pull requests with auto-fix's permission, and auto-fix is off, so no card is planned."
	default:
		a.UnitTest.Why = "A pull request merged into an auto-fix target gets a draft with unit tests that follow the coding policy, except in an automation repository or one watched by Unit tests (CI)."
	}
	return a
}
