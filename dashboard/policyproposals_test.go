package main

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The policy proposal store (D-152, docs/designs/policy-proposals.md §5).

func gapAt(title string, line int) policyGap {
	return policyGap{Cited: citeGeneral, Title: title, Rule: "DO x.", Severity: "high", Path: "s.go", Line: line, Finding: "s.go: " + title}
}

func gapSource(card string, pr int) policyGapSource {
	return policyGapSource{Card: card, Owner: "loop", Repo: "laundry-api", Number: pr, Commit: "abc"}
}

func proposalOf(t *testing.T, st Store, id string) PolicyProposal {
	t.Helper()
	ps, err := st.PolicyProposals(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("no proposal %s in %d", id, len(ps))
	return PolicyProposal{}
}

func recordGaps(t *testing.T, st Store, src policyGapSource, gaps ...policyGap) []ProposalSeen {
	t.Helper()
	seen, res, err := st.RecordPolicyGaps(context.Background(), "p-1", policyKindBE, src, gaps)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range res.NewEvents {
		if e.Type != NoticeRaised || e.Payload.Rule != kindPolicyProposal {
			t.Errorf("a write emitted %+v", e)
		}
	}
	if len(res.NewEvents) != len(res.PolicyProposals) {
		t.Errorf("%d event(s) for %d row(s)", len(res.NewEvents), len(res.PolicyProposals))
	}
	return seen
}

// TC-1342
func TestRecordPolicyGaps(t *testing.T) {
	ctx := context.Background()
	st := NewMemStore(1)
	if s := recordGaps(t, st, gapSource("c1", 7), gapAt("Lock first", 4), gapAt("Lock  FIRST", 9)); !reflect.DeepEqual(s, []ProposalSeen{
		{ID: "PP-1", Severity: "high", New: true, NewPR: true}, {ID: "PP-1", Severity: "high"}}) {
		t.Fatalf("two gaps with one title: %+v", s)
	}
	// The same card again, with new words: nothing changes and nobody is told.
	if s := recordGaps(t, st, gapSource("c1", 7), gapAt("Take the lock before", 4)); s[0].New || s[0].NewPR || proposalOf(t, st, "PP-1").Seen != 2 {
		t.Errorf("a card handled twice: %+v", s)
	}
	// An open proposal cannot be cited; its id is treated as GENERAL.
	cite := gapAt("Something else", 4)
	cite.Cited = "PP-1"
	if s := recordGaps(t, st, gapSource("c2", 8), cite); s[0].ID != "PP-2" || !s[0].New {
		t.Errorf("citing an open proposal: %+v", s)
	}
	if _, err := st.DecidePolicyProposal(ctx, "PP-1", proposalApprove, "Read inside the lock", proposalOf(t, st, "PP-1").Rev, testEmail); err != nil {
		t.Fatal(err)
	}
	cite.Severity = "critical"
	if s := recordGaps(t, st, gapSource("c3", 9), cite); s[0].ID != "PP-1" || s[0].New || !s[0].NewPR {
		t.Errorf("citing an approved proposal: %+v", s)
	}
	if p := proposalOf(t, st, "PP-1"); p.Severity != "critical" || p.Seen != 3 || p.Occurrences[0].Finding != cite.Finding || p.Occurrences[0].Number != 9 {
		t.Errorf("the newest occurrence is lost: %+v", p)
	}
	// The other catalog's reviewer, and another product, do not share it.
	seen, _, err := st.RecordPolicyGaps(ctx, "p-1", policyKindFE, gapSource("c4", 9), []policyGap{cite})
	if err != nil || !seen[0].New {
		t.Errorf("another kind: %+v %v", seen, err)
	}
	if seen, _, err = st.RecordPolicyGaps(ctx, "p-2", policyKindBE, policyGapSource{Card: "c5", Owner: "x", Repo: "y", Number: 1}, []policyGap{cite}); err != nil || !seen[0].New {
		t.Errorf("another product: %+v %v", seen, err)
	}
	// A dismissed one still counts, and is still told once per pull request.
	if _, err := st.DecidePolicyProposal(ctx, "PP-2", proposalDismiss, "no", proposalOf(t, st, "PP-2").Rev, testEmail); err != nil {
		t.Fatal(err)
	}
	if s := recordGaps(t, st, gapSource("c6", 10), gapAt("something else", 1)); s[0].ID != "PP-2" || !s[0].NewPR || proposalOf(t, st, "PP-2").Status != proposalDismissed {
		t.Errorf("a dismissed proposal: %+v", s)
	}
	// Ten new ones of one review, then the rest refused, with no error.
	var many []policyGap
	for i := 0; i < 12; i++ {
		many = append(many, gapAt(fmt.Sprintf("Gap %d", i), 100+i))
	}
	s := recordGaps(t, st, gapSource("c7", 11), many...)
	if s[9].Refused != "" || s[10].Refused == "" || s[11].Refused == "" {
		t.Errorf("the limit of one review: %+v", s)
	}
	for n := 0; openProposals(mustProposals(t, st)) < proposalOpenMax+2; n++ { // p-1 fe and p-2 each hold one
		if s := recordGaps(t, st, gapSource(fmt.Sprintf("d%d", n), 12), gapAt(fmt.Sprintf("More %d", n), 1)); s[0].Refused != "" {
			break
		}
	}
	if s := recordGaps(t, st, gapSource("last", 13), gapAt("One too many", 1), gapAt("More 0", 2)); s[0].Refused == "" || s[1].Refused != "" {
		t.Errorf("the limit of a product: %+v", s)
	}
	for i := 0; i < 30; i++ {
		recordGaps(t, st, gapSource(fmt.Sprintf("e%d", i), 20+i), gapAt("More 0", 2))
	}
	if p := proposalOf(t, st, seenID(t, st, "More 0")); len(p.Occurrences) != proposalOccurrenceMax || p.Seen != 32 || p.Occurrences[0].Number != 49 {
		t.Errorf("%d occurrences of %d, newest %+v", len(p.Occurrences), p.Seen, p.Occurrences[0])
	}
}

func mustProposals(t *testing.T, st Store) []PolicyProposal {
	t.Helper()
	ps, err := st.PolicyProposals(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

func seenID(t *testing.T, st Store, title string) string {
	t.Helper()
	for _, p := range mustProposals(t, st) {
		if p.Title == title {
			return p.ID
		}
	}
	t.Fatalf("no proposal titled %q", title)
	return ""
}

// TC-1343
func TestPolicyProposalDecisions(t *testing.T) {
	ctx := context.Background()
	value := map[string]string{proposalApprove: "Read inside the lock", proposalAdd: "GO-512", proposalDismiss: "not worth it"}
	for _, from := range proposalStatuses {
		for action, mv := range proposalMoves {
			st := NewMemStore(1)
			recordGaps(t, st, gapSource("c1", 7), gapAt("Lock first", 4))
			st.mu.Lock()
			p := st.policyProposals["PP-1"]
			p.Status, p.Label, p.PolicyID = from, "old", "GO-1"
			st.policyProposals["PP-1"] = p
			st.mu.Unlock()
			res, err := st.DecidePolicyProposal(ctx, "PP-1", action, value[action], 1, testEmail)
			if allowed := containsFold(mv.From, from); allowed != (err == nil) {
				t.Errorf("%s from %s: %v", action, from, err)
				continue
			} else if !allowed {
				continue
			}
			got := proposalOf(t, st, "PP-1")
			if got.Status != mv.To || got.Rev != 2 || got.ChangedBy != actorHandle(testEmail) || len(res.NewEvents) != 1 || strings.Contains(res.NewEvents[0].Text, "@") {
				t.Errorf("%s from %s left %+v, events %+v", action, from, got, res.NewEvents)
			}
			if action == proposalReopen && (got.Label != "" || got.PolicyID != "") {
				t.Errorf("a reopened proposal keeps %q %q", got.Label, got.PolicyID)
			}
		}
	}
	st := NewMemStore(1)
	g := gapAt("Lock first", 4)
	g.Scope, g.Example = "a/**", "code"
	recordGaps(t, st, gapSource("c1", 7), g)
	for _, bad := range []struct {
		id, action, value string
		rev               int
	}{{"PP-1", proposalApprove, "", 1}, {"PP-1", proposalApprove, "see [GO-1]", 1}, {"PP-1", proposalApprove, "two\nlines", 1}, {"PP-1", proposalApprove, strings.Repeat("x", 101), 1},
		{"PP-1", proposalApprove, "a\u202eb", 1}, {"PP-1", proposalDismiss, " ", 1}, {"PP-1", proposalDismiss, strings.Repeat("x", 501), 1}, {"PP-1", "delete", "", 1}} {
		if _, err := st.DecidePolicyProposal(ctx, bad.id, bad.action, bad.value, bad.rev, testEmail); !errors.Is(err, ErrRejected) {
			t.Errorf("%s %.20q: %v", bad.action, bad.value, err)
		}
	}
	if _, err := st.DecidePolicyProposal(ctx, "PP-1", proposalDismiss, "x", 0, testEmail); !errors.Is(err, errProposalStale) {
		t.Errorf("a stale page: %v", err)
	}
	if _, err := st.DecidePolicyProposal(ctx, "PP-9", proposalDismiss, "x", 1, testEmail); !errors.Is(err, errProposalNotFound) {
		t.Errorf("an unknown id: %v", err)
	}
	if _, err := st.DecidePolicyProposal(ctx, "PP-1", proposalApprove, "ok", 1, testEmail); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"FE-512", "GO-12", "go-512", "GO-5120"} {
		if _, err := st.DecidePolicyProposal(ctx, "PP-1", proposalAdd, id, 2, testEmail); !errors.Is(err, ErrRejected) {
			t.Errorf("the id %s was taken: %v", id, err)
		}
	}
	if policyIDPrefix(policyKindFE) != "FE" || policyIDPrefix(policyKindAuto) != "AT" {
		t.Error("a kind's id prefix is wrong")
	}
	// Redacting leaves no text, whatever the status.
	if _, err := st.RedactPolicyProposal(ctx, "PP-1", 2, testEmail); err != nil {
		t.Fatal(err)
	}
	if p := proposalOf(t, st, "PP-1"); p.Rule+p.Scope+p.Example+p.Label+p.Note+p.Occurrences[0].Finding != "" || p.Title != "PP-1, removed" || p.Status != proposalApproved || p.Occurrences[0].Number != 7 {
		t.Errorf("after the redaction: %+v", p)
	}
}

// TC-1344
func TestPolicyProposalsAreStored(t *testing.T) {
	sql := schemaSQL(t)["32-policy-proposals.sql"]
	for prop, want := range map[string][]string{"status": proposalStatuses, "severity": {"high", "critical"}} {
		m := regexp.MustCompile(`ALTER PROPERTY PolicyProposal\.` + prop + `\s+REGEXP '([^']+)'`).FindStringSubmatch(sql)
		if m == nil {
			t.Fatalf("PolicyProposal.%s declares no regexp", prop)
		}
		got, want := strings.Split(m[1], "|"), append([]string(nil), want...)
		sort.Strings(got)
		sort.Strings(want)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the DDL's %s is %v, Go's %v", prop, got, want)
		}
	}
	ctx := context.Background()
	st := NewMemStore(1)
	recordGaps(t, st, gapSource("c1", 7), gapAt("Lock first", 4))
	ro := readOnly{st}
	_, _, e1 := ro.RecordPolicyGaps(ctx, "p-1", policyKindBE, gapSource("c1", 7), nil)
	_, e2 := ro.AddPolicyProposal(ctx, PolicyProposal{}, testEmail)
	_, e3 := ro.DecidePolicyProposal(ctx, "PP-1", proposalApprove, "x", 1, testEmail)
	_, e4 := ro.RedactPolicyProposal(ctx, "PP-1", 1, testEmail)
	for i, err := range []error{e1, e2, e3, e4} {
		if !errors.Is(err, ErrRejected) {
			t.Errorf("the past took write %d: %v", i+1, err)
		}
	}
	// What the caller holds is a copy.
	proposalOf(t, st, "PP-1").Occurrences[0].Finding = "changed"
	if proposalOf(t, st, "PP-1").Occurrences[0].Finding == "changed" {
		t.Error("a caller can change the stored occurrences")
	}
}

// casePolicyProposals runs against both stores: what a mixed call kept, a decision and its texts read back, and
// ArcadeStore finds them again after a restart.
func casePolicyProposals(t *testing.T, s Store) {
	ctx := context.Background()
	var gaps []policyGap
	for i := 0; i < proposalNewPerReview+1; i++ {
		gaps = append(gaps, gapAt(fmt.Sprintf("Gap %d", i), i+1))
	}
	seen := recordGaps(t, s, gapSource("c1", 7), gaps...)
	if seen[0].ID != "PP-1" || seen[proposalNewPerReview].Refused == "" {
		t.Fatalf("a mixed call: %+v", seen)
	}
	if _, err := s.DecidePolicyProposal(ctx, "PP-2", proposalApprove, "A name", 1, testEmail); err != nil {
		t.Fatal(err)
	}
	x := &policyIndex{Kind: policyKindBE, Series: []policySeries{{ID: "GO-600", Last: 6}}}
	if _, err := s.NumberPolicyProposal(ctx, "PP-2", 2, x, "GO-600", false, testEmail); err != nil { // D-157
		t.Fatal(err)
	}
	if r, err := s.NumberPolicyProposal(ctx, "PP-2", 3, x, "GO-600", false, testEmail); err != nil || !isZeroResult(r) {
		t.Errorf("an unchanged number: %+v %v", r, err)
	}
	if p := proposalOf(t, s, "PP-2"); p.DraftID != "GO-607" || p.DraftAt == 0 || p.Rev != 3 {
		t.Errorf("numbered: %+v", p)
	}
	before := mustProposals(t, s)
	if a, ok := s.(*ArcadeStore); ok {
		again, err := NewArcadeStoreFor(ctx, a.arc, 1, a.tenant)
		if err != nil {
			t.Fatal(err)
		}
		if after := mustProposals(t, again); !reflect.DeepEqual(before, after) {
			t.Errorf("after a restart:\n%+v\nwant\n%+v", after, before)
		}
	}
	if len(before) != proposalNewPerReview || proposalOf(t, s, "PP-2").Label != "A name" {
		t.Errorf("%d proposals", len(before))
	}
}
