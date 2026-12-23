package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Policy proposals (D-152, docs/designs/policy-proposals.md §5): what the coding policies miss, kept until a
// person decides. The store records and decides; a person writes the policy in its own repository.

// A proposal's statuses, constrained by schema/32-policy-proposals.sql.
const (
	proposalOpen      = "open"
	proposalApproved  = "approved"
	proposalAdded     = "added"
	proposalDismissed = "dismissed"
)

var proposalStatuses = []string{proposalOpen, proposalApproved, proposalAdded, proposalDismissed}

// The actions of the page. redact is its own store method: it moves no status.
const (
	proposalApprove = "approve"
	proposalAdd     = "add"
	proposalDismiss = "dismiss"
	proposalReopen  = "reopen"
	proposalRedact  = "redact"
)

// proposalMoves is where each action leads from each status it is allowed in.
var proposalMoves = map[string]struct {
	From []string
	To   string
}{
	proposalApprove: {[]string{proposalOpen}, proposalApproved},
	proposalAdd:     {[]string{proposalApproved}, proposalAdded},
	proposalDismiss: {[]string{proposalOpen, proposalApproved}, proposalDismissed},
	proposalReopen:  {[]string{proposalDismissed, proposalApproved, proposalAdded}, proposalOpen},
}

const (
	kindPolicyProposal    = "policy:proposal"
	proposalOpenMax       = 200 // open proposals of one product
	proposalNewPerReview  = 10
	proposalOccurrenceMax = 20
	proposalLabelMax      = 100 // runes
	proposalNoteMax       = 500 // bytes
)

var (
	errProposalNotFound = errors.New("No such policy proposal.")
	errProposalStale    = errors.New("This proposal changed since the page was shown. Read it again, then decide.")
	policyIDRe          = regexp.MustCompile(`^[A-Z]{2,6}-[0-9]{3}$`)
)

// PolicyOccurrence is one place a proposal's gap was found.
type PolicyOccurrence struct {
	Repo     string `json:"repo"` // owner/repo
	Number   int    `json:"number"`
	Path     string `json:"path,omitempty"`
	Line     int    `json:"line,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Card     string `json:"card,omitempty"`
	Severity string `json:"severity"`
	Finding  string `json:"finding,omitempty"`
	At       int64  `json:"at"`
}

// PolicyProposal is a candidate for a coding policy.
type PolicyProposal struct {
	ID, ProductID, Kind         string
	Title, Rule, Scope, Example string
	// Label is what later reviewers read: an admin types it when approving, never a model.
	Label                  string
	Severity, Status       string
	PolicyID, Note         string
	Occurrences            []PolicyOccurrence // the newest first
	Seen, Rev              int
	ChangedBy              string
	ChangedAt, FirstSeenAt int64
	// DraftID is the number kept for the policy while it is not published (D-157), DraftAt since when.
	DraftID string
	DraftAt int64
}

// Clone copies a proposal with its occurrences.
func (p PolicyProposal) Clone() PolicyProposal {
	p.Occurrences = append([]PolicyOccurrence(nil), p.Occurrences...)
	return p
}

// LastAt is when the gap was last seen.
func (p PolicyProposal) LastAt() int64 {
	if len(p.Occurrences) > 0 {
		return p.Occurrences[0].At
	}
	return p.FirstSeenAt
}

// policyGapSource is the review the gaps of one call come from.
type policyGapSource struct {
	Card, Owner, Repo, Commit string
	Number                    int
}

// ProposalSeen is what became of one gap. Refused is why it was not kept; "" when it was.
type ProposalSeen struct {
	ID, Severity, Refused string
	New                   bool // the proposal was made now
	NewPR                 bool // the proposal had not been seen on this pull request
}

// policyIDPrefix is the prefix of a catalog kind's policy ids.
func policyIDPrefix(kind string) string {
	if sh, ok := policyShapes[kind]; ok {
		return strings.TrimSuffix(sh.id, "-XXX")
	}
	return "GO"
}

func proposalNumber(id string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(id, "PP-"))
	return n
}

func sameProposalTitle(a, b string) bool {
	norm := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	return norm(a) != "" && norm(a) == norm(b)
}

// proposalsLocked are the proposals by number, the newest first. Caller holds s.mu.
func (s *MemStore) proposalsLocked() []PolicyProposal {
	out := make([]PolicyProposal, 0, len(s.policyProposals))
	for _, p := range s.policyProposals {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return proposalNumber(out[i].ID) > proposalNumber(out[j].ID) })
	return out
}

// PolicyProposals are every proposal, the newest first.
func (s *MemStore) PolicyProposals(ctx context.Context) ([]PolicyProposal, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := s.proposalsLocked()
	for i := range out {
		out[i] = out[i].Clone()
	}
	return out, nil
}

func (s *MemStore) restorePolicyProposals(list []PolicyProposal) {
	s.policyProposals = map[string]PolicyProposal{}
	for _, p := range list {
		s.policyProposals[p.ID] = p.Clone()
	}
}

// putProposalLocked stores p with its next revision and announces it. Caller holds s.mu.
func (s *MemStore) putProposalLocked(p PolicyProposal, text, card string) Event {
	if s.policyProposals == nil {
		s.policyProposals = map[string]PolicyProposal{}
	}
	p.Rev++
	s.policyProposals[p.ID] = p.Clone()
	return s.raiseLocked(p.ProductID, NoticeIn{Kind: kindPolicyProposal, Text: "Policy proposal " + text, Card: card})
}

// newProposalLocked gives p the next id. refused says why it may not be made. Caller holds s.mu.
func (s *MemStore) newProposalLocked(p PolicyProposal) (out PolicyProposal, refused string) {
	open, last := 0, 0
	for _, cur := range s.policyProposals {
		last = max(last, proposalNumber(cur.ID))
		if cur.ProductID == p.ProductID && cur.Status == proposalOpen {
			open++
		}
	}
	if open >= proposalOpenMax {
		return p, fmt.Sprintf("This product has %d open policy proposals already. Decide some of them first.", proposalOpenMax)
	}
	p.ID, p.Status = "PP-"+strconv.Itoa(last+1), proposalOpen
	return p, ""
}

func (p *PolicyProposal) addOccurrence(o PolicyOccurrence) {
	p.Occurrences = append([]PolicyOccurrence{o}, p.Occurrences...)
	if len(p.Occurrences) > proposalOccurrenceMax {
		p.Occurrences = p.Occurrences[:proposalOccurrenceMax]
	}
	p.Seen++
	if prSeverityRank(o.Severity) > prSeverityRank(p.Severity) {
		p.Severity = o.Severity
	}
}

// RecordPolicyGaps keeps the gaps of one review of productID, one answer per gap (§5). A gap that may not be
// kept is answered with Refused and no error: an error would make the caller's transaction drop the gaps
// already kept while this projection holds them.
func (s *MemStore) RecordPolicyGaps(ctx context.Context, productID, kind string, src policyGapSource, gaps []policyGap) ([]ProposalSeen, Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.masterPtr(productID) == nil {
		return nil, Result{}, ErrNotFound
	}
	repo, now := src.Owner+"/"+src.Repo, time.Now().Unix()
	before := s.proposalsLocked()
	for i := range before {
		before[i] = before[i].Clone()
	}
	seenBefore := func(g policyGap) string {
		for _, p := range before {
			for _, o := range p.Occurrences {
				if o.Card == src.Card && o.Path == g.Path && o.Line == g.Line && (g.Path != "" || o.Finding == g.Finding) {
					return p.ID
				}
			}
		}
		return ""
	}
	target := func(g policyGap) (PolicyProposal, bool) {
		if p, ok := s.policyProposals[g.Cited]; ok && p.Kind == kind && p.Status == proposalApproved {
			m := s.masterPtr(p.ProductID)
			if p.ProductID == productID || (m != nil && productOwns(m.Repos, src.Owner, src.Repo)) {
				return p.Clone(), true
			}
		}
		for _, p := range s.proposalsLocked() {
			if p.ProductID == productID && p.Kind == kind && (sameProposalTitle(p.Title, g.Title) || sameProposalTitle(p.Label, g.Title)) {
				return p.Clone(), true
			}
		}
		return PolicyProposal{}, false
	}
	out := make([]ProposalSeen, 0, len(gaps))
	var res Result
	made := 0
	for _, g := range gaps {
		if id := seenBefore(g); id != "" {
			out = append(out, ProposalSeen{ID: id, Severity: g.Severity})
			continue
		}
		occ := PolicyOccurrence{Repo: repo, Number: src.Number, Path: g.Path, Line: g.Line, Commit: src.Commit,
			Card: src.Card, Severity: g.Severity, Finding: g.Finding, At: now}
		p, found := target(g)
		seen := ProposalSeen{Severity: g.Severity, New: !found, NewPR: true}
		text := " seen again"
		if !found {
			var refused string
			p, refused = s.newProposalLocked(PolicyProposal{ProductID: productID, Kind: kind, Title: g.Title, Rule: g.Rule,
				Scope: g.Scope, Example: g.Example, Severity: g.Severity, FirstSeenAt: now, ChangedAt: now})
			if made >= proposalNewPerReview {
				refused = fmt.Sprintf("One review makes at most %d policy proposals.", proposalNewPerReview)
			}
			if refused != "" {
				out = append(out, ProposalSeen{Severity: g.Severity, Refused: refused})
				continue
			}
			made++
			text = " (" + g.Severity + ") opened"
		}
		for _, o := range p.Occurrences {
			if o.Number == src.Number && strings.EqualFold(o.Repo, repo) {
				seen.NewPR = false
			}
		}
		p.addOccurrence(occ)
		seen.ID = p.ID
		res.NewEvents = append(res.NewEvents, s.putProposalLocked(p, p.ID+text, src.Card))
		res.PolicyProposals = append(res.PolicyProposals, s.policyProposals[p.ID].Clone())
		out = append(out, seen)
	}
	if len(res.NewEvents) > 0 {
		res.Floor = s.floor()
	}
	return out, res, nil
}

// AddPolicyProposal opens a proposal a person found. Its texts are checked by the caller.
func (s *MemStore) AddPolicyProposal(ctx context.Context, p PolicyProposal, actor string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.masterPtr(p.ProductID) == nil {
		return Result{}, ErrNotFound
	}
	for _, cur := range s.proposalsLocked() {
		if cur.ProductID == p.ProductID && cur.Kind == p.Kind && (sameProposalTitle(cur.Title, p.Title) || sameProposalTitle(cur.Label, p.Title)) {
			return Result{}, reject(cur.ID + " has this title already.")
		}
	}
	p, refused := s.newProposalLocked(p)
	if refused != "" {
		return Result{}, reject(refused)
	}
	now := time.Now().Unix()
	p.FirstSeenAt, p.ChangedAt, p.ChangedBy, p.Rev, p.Seen = now, now, actorHandle(actor), 0, len(p.Occurrences)
	for i := range p.Occurrences {
		p.Occurrences[i].At = now
	}
	return s.proposalResultLocked(p, " ("+p.Severity+") added by "+p.ChangedBy, p.ID+" was added."), nil
}

func (s *MemStore) proposalResultLocked(p PolicyProposal, text, toast string) Result {
	ev := s.putProposalLocked(p, p.ID+text, "")
	return Result{Floor: s.floor(), NewEvents: []Event{ev}, PolicyProposals: []PolicyProposal{s.policyProposals[p.ID].Clone()}, Toast: toast}
}

// proposalAtLocked is the proposal at the revision the page showed. Caller holds s.mu.
func (s *MemStore) proposalAtLocked(id string, rev int) (PolicyProposal, error) {
	p, ok := s.policyProposals[id]
	if !ok {
		return PolicyProposal{}, errProposalNotFound
	}
	if p.Rev != rev {
		return PolicyProposal{}, errProposalStale
	}
	return p.Clone(), nil
}

// proposalLabelOK: one line later reviewers read, with nothing in it that could look like a citation or a fence.
func proposalLabelOK(l string) bool {
	if l == "" || len([]rune(l)) > proposalLabelMax || strings.ContainsAny(l, "[]`") {
		return false
	}
	for _, r := range l {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return false
		}
	}
	return true
}

// DecidePolicyProposal applies one of proposalMoves. value is the label, the policy id or the note it needs.
func (s *MemStore) DecidePolicyProposal(ctx context.Context, id, action, value string, rev int, actor string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.proposalAtLocked(id, rev)
	if err != nil {
		return Result{}, err
	}
	mv, ok := proposalMoves[action]
	if !ok || !containsFold(mv.From, p.Status) {
		return Result{}, reject("A proposal that is " + p.Status + " cannot do that.")
	}
	value = strings.TrimSpace(value)
	done := ""
	switch action {
	case proposalApprove:
		if !proposalLabelOK(value) {
			return Result{}, reject(fmt.Sprintf("Write the name later reviewers will read: one line, at most %d characters, without [ ] or backticks.", proposalLabelMax))
		}
		p.Label, done = value, "approved"
	case proposalAdd:
		want := policyIDPrefix(p.Kind)
		if !policyIDRe.MatchString(value) || !strings.HasPrefix(value, want+"-") {
			return Result{}, reject("Enter the published policy's id, such as " + want + "-512.")
		}
		for _, cur := range s.proposalsLocked() {
			if cur.ID != p.ID && cur.DraftID == value && cur.holdsNumber() {
				return Result{}, reject(value + " is the number of " + cur.ID + ". Press Sync there to give that one another number.")
			}
		}
		p.PolicyID, p.DraftID, p.DraftAt, done = value, "", 0, "added as "+value
	case proposalDismiss:
		if value == "" || len(value) > proposalNoteMax {
			return Result{}, reject(fmt.Sprintf("Say why, in at most %d characters.", proposalNoteMax))
		}
		p.Note, p.DraftID, p.DraftAt, done = value, "", 0, "dismissed"
	case proposalReopen:
		p.Label, p.PolicyID, done = "", "", "reopened"
	}
	p.Status, p.ChangedBy, p.ChangedAt = mv.To, actorHandle(actor), time.Now().Unix()
	return s.proposalResultLocked(p, " "+done+" by "+p.ChangedBy, id+" was "+done+"."), nil
}

// NumberPolicyProposal keeps a policy number for a proposal (docs/designs/policy-numbers.md §3.5): the one it has
// when that is in the series, else the series' next. next leaves a number that is published. The zero Result
// means that nothing changed.
func (s *MemStore) NumberPolicyProposal(ctx context.Context, id string, rev int, idx *policyIndex, series string, next bool, actor string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.proposalAtLocked(id, rev)
	if err != nil {
		return Result{}, err
	}
	if p.Status != proposalOpen && p.Status != proposalApproved {
		return Result{}, reject("A proposal that is " + p.Status + " needs no number.")
	}
	if idx == nil || idx.Kind != p.Kind || idx.find(series) == nil {
		return Result{}, reject("Choose one of the policy series.")
	}
	if p.DraftID != "" && policySeriesOf(p.DraftID) == series {
		if _, published := idx.Policies[p.DraftID]; !next || !published {
			return Result{}, nil
		}
	}
	num, ok := idx.nextNumber(series, numbersHeld(s.proposalsLocked(), p.ID))
	if !ok {
		return Result{}, reject("The series " + series + " is full. Choose another one.")
	}
	p.DraftID, p.DraftAt = num, time.Now().Unix()
	p.ChangedBy, p.ChangedAt = actorHandle(actor), p.DraftAt
	return s.proposalResultLocked(p, " got the number "+num+" by "+p.ChangedBy, id+" is now "+num+"."), nil
}

// RedactPolicyProposal empties every text of a proposal for good: the way to remove what a detector missed.
func (s *MemStore) RedactPolicyProposal(ctx context.Context, id string, rev int, actor string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.proposalAtLocked(id, rev)
	if err != nil {
		return Result{}, err
	}
	p.Title, p.Rule, p.Scope, p.Example, p.Label, p.Note = id+", removed", "", "", "", "", ""
	for i := range p.Occurrences {
		p.Occurrences[i].Finding = ""
	}
	p.ChangedBy, p.ChangedAt = actorHandle(actor), time.Now().Unix()
	return s.proposalResultLocked(p, " redacted by "+p.ChangedBy, "The text of "+id+" was removed."), nil
}

// ---- ArcadeStore ----

func (s *ArcadeStore) PolicyProposals(ctx context.Context) ([]PolicyProposal, error) {
	return s.proj.PolicyProposals(ctx)
}

func (s *ArcadeStore) RecordPolicyGaps(ctx context.Context, productID, kind string, src policyGapSource, gaps []policyGap) ([]ProposalSeen, Result, error) {
	var seen []ProposalSeen
	res, err := s.mutate(ctx, func() (Result, error) {
		var r Result
		var err error
		seen, r, err = s.proj.RecordPolicyGaps(ctx, productID, kind, src, gaps)
		return r, err
	})
	return seen, res, err
}

func (s *ArcadeStore) AddPolicyProposal(ctx context.Context, p PolicyProposal, actor string) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.AddPolicyProposal(ctx, p, actor) })
}

func (s *ArcadeStore) DecidePolicyProposal(ctx context.Context, id, action, value string, rev int, actor string) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.DecidePolicyProposal(ctx, id, action, value, rev, actor) })
}

func (s *ArcadeStore) RedactPolicyProposal(ctx context.Context, id string, rev int, actor string) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.RedactPolicyProposal(ctx, id, rev, actor) })
}

func (s *ArcadeStore) NumberPolicyProposal(ctx context.Context, id string, rev int, idx *policyIndex, series string, next bool, actor string) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.NumberPolicyProposal(ctx, id, rev, idx, series, next, actor) })
}

func (s *ArcadeStore) writePolicyProposal(ctx context.Context, tx *ArcadeTx, p PolicyProposal) error {
	occ, err := json.Marshal(p.Occurrences)
	if err != nil {
		return err
	}
	return s.upsert(ctx, tx, "PolicyProposal", p.ID, map[string]any{
		"productId": p.ProductID, "kind": p.Kind, "title": p.Title, "rule": p.Rule, "scope": p.Scope, "example": p.Example,
		"label": p.Label, "severity": p.Severity, "status": p.Status, "policyId": p.PolicyID, "note": p.Note,
		"occurrencesJSON": string(occ), "seen": p.Seen, "rev": p.Rev, "changedBy": p.ChangedBy, "changedAt": p.ChangedAt,
		"firstAt": p.FirstSeenAt, "draftId": p.DraftID, "draftAt": p.DraftAt,
	})
}

func (s *ArcadeStore) loadPolicyProposals(ctx context.Context) ([]PolicyProposal, error) {
	var rows []struct {
		ID, ProductID, Kind, Title, Rule, Scope, Example, Label string
		Severity, Status, PolicyID, Note, OccurrencesJSON       string
		Seen, Rev                                               int
		ChangedBy                                               string
		ChangedAt, FirstAt, DraftAt                             int64
		DraftID                                                 string
	}
	if err := s.arc.Query(ctx,
		`SELECT id, productId, kind, title, rule, scope, example, label, severity, status, policyId, note,
		        occurrencesJSON, seen, rev, changedBy, changedAt, firstAt, draftId, draftAt
		 FROM PolicyProposal WHERE tenantId = :t`,
		map[string]any{"t": s.tenant}, &rows); err != nil {
		return nil, err
	}
	out := make([]PolicyProposal, 0, len(rows))
	for _, r := range rows {
		p := PolicyProposal{ID: r.ID, ProductID: r.ProductID, Kind: r.Kind, Title: r.Title, Rule: r.Rule, Scope: r.Scope, Example: r.Example,
			Label: r.Label, Severity: r.Severity, Status: r.Status, PolicyID: r.PolicyID, Note: r.Note, Seen: r.Seen, Rev: r.Rev,
			ChangedBy: r.ChangedBy, ChangedAt: r.ChangedAt, FirstSeenAt: r.FirstAt, DraftID: r.DraftID, DraftAt: r.DraftAt}
		if r.OccurrencesJSON != "" {
			if err := json.Unmarshal([]byte(r.OccurrencesJSON), &p.Occurrences); err != nil {
				return nil, fmt.Errorf("policy proposal %s: its occurrences are unreadable", r.ID)
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// ---- the past ----

func (readOnly) RecordPolicyGaps(context.Context, string, string, policyGapSource, []policyGap) ([]ProposalSeen, Result, error) {
	return nil, Result{}, reject(replayRefusal)
}

func (readOnly) AddPolicyProposal(context.Context, PolicyProposal, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}

func (readOnly) DecidePolicyProposal(context.Context, string, string, string, int, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}

func (readOnly) RedactPolicyProposal(context.Context, string, int, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}

func (readOnly) NumberPolicyProposal(context.Context, string, int, *policyIndex, string, bool, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
