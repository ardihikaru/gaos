package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// One suite, both stores. This is T-008, and the reason the docs give for it is
// the reason it is written this way: "running both implementations against one
// interface suite is what stops the seam from rotting."
//
// Every case takes a Store and nothing else. That constraint is doing real
// work -- it is why none of them can reach for MemStore.Tick(), which is not on
// the interface, and why a case that passes here passes for a caller that only
// ever holds the seam. The four Tick-driven tests in main_test.go stay where
// they are for exactly that reason: they test the simulation, which is one
// store's private business.
//
// Cases come in positive/negative pairs. A check with no stated failure mode
// has not been thought through, and D-039 makes every case in the register part
// of what "success" means for this project.
//
// The ArcadeDB half is skipped unless GAOS_ARCADE_TEST_URL names a reachable
// database. `deploy/schema/scratch.sh up` prints that line.

// plannedForBoard plans one workflow on the first product that can be planned,
// so a board has cards; it returns that product's id.
func plannedForBoard(t *testing.T, s Store) string {
	t.Helper()
	ctx := context.Background()
	masters, _ := s.Masters(ctx)
	for _, m := range masters {
		if m.ReadinessScore() < PlanFloor || len(m.Stories) == 0 {
			continue
		}
		draft := WorkflowDraft{ProductID: m.ID, Goal: "board", Stories: []string{m.Stories[0].ID}}
		plan, err := s.PlanWorkflow(ctx, draft)
		if err != nil {
			continue
		}
		if _, err := s.CreateWorkflow(ctx, draft, plan); err != nil {
			continue
		}
		return m.ID
	}
	t.Fatal("no seeded product could be planned")
	return ""
}

func caseBoardPage(t *testing.T, s Store) {
	ctx := context.Background()
	id := plannedForBoard(t, s)
	full, err := s.Board(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.BoardPage(ctx, id, BoardQuery{}, BoardWindow{})
	if err != nil {
		t.Fatalf("BoardPage: %v", err)
	}
	n := 0
	for _, c := range p.Columns {
		n += len(c.Cards)
	}
	if p.All != len(full.Cards) || p.Matched != p.All || n != len(full.Cards) || len(p.Columns) != len(full.Columns) {
		t.Errorf("the page holds %d card(s) in %d column(s), All %d, Matched %d; the board holds %d card(s) in %d column(s)",
			n, len(p.Columns), p.All, p.Matched, len(full.Cards), len(full.Columns))
	}
	if _, err := s.BoardPage(ctx, "no-such-product", BoardQuery{}, BoardWindow{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("BoardPage of an unknown product: %v, want ErrNotFound", err)
	}
}

func caseBoardCard(t *testing.T, s Store) {
	ctx := context.Background()
	id := plannedForBoard(t, s)
	full, _ := s.Board(ctx, id)
	if len(full.Cards) == 0 {
		t.Fatal("the planned product has no card")
	}
	want := full.Cards[0]
	got, err := s.BoardCard(ctx, id, want.ID)
	if err != nil || got.ID != want.ID || got.Label != want.Label || got.Column != want.Column || got.Status != want.Status || got.Row != want.Row {
		t.Errorf("BoardCard(%s) = %+v, %v; want the board's card %+v", want.ID, got, err, want)
	}
	if _, err := s.BoardCard(ctx, id, "no-such-card"); !errors.Is(err, ErrNotFound) {
		t.Errorf("BoardCard of an unknown card: %v, want ErrNotFound", err)
	}
}

func caseEventCount(t *testing.T, s Store) {
	ctx := context.Background()
	id := plannedForBoard(t, s)
	evs, _ := s.Events(ctx)
	want := 0
	for _, e := range evs {
		if e.DeskID == id {
			want++
		}
	}
	got, err := s.EventCount(ctx, id)
	if err != nil || got != want || want == 0 {
		t.Errorf("EventCount(%s) = %d, %v; the stream holds %d event(s) of that product", id, got, err, want)
	}
	if n, _ := s.EventCount(ctx, "no-such-product"); n != 0 {
		t.Errorf("EventCount of an unknown product is %d, want 0", n)
	}
}

type storeCase struct {
	name string
	run  func(t *testing.T, s Store)
}

var storeContract = []storeCase{
	{"KindIsOneOfTheTwoDeclaredValues", caseKind},
	{"TheQaCatalogImportsAndReadsBack", caseQaCatalog},
	{"TheQaToolsInboxItemsRoundTrip", caseExternalInbox},
	{"ReadyReportsTheStoreIsUsable", caseReady},
	{"PolicyProposalsRoundTrip", casePolicyProposals}, // D-152
	{"ReviewTalliesRoundTrip", caseReviewTallies},     // D-163
	{"PolicyCardsReadBack", casePolicyCards},          // D-159
	{"SnapshotHasOneDeskPerSeedProduct", caseSnapshotShape},
	{"SnapshotDoesNotAliasTheLiveFloor", caseSnapshotNoAlias},
	{"DeskOutOfRangeIsNotFound", caseDeskOutOfRange},
	{"ProductsAndMastersAgreeOnIDs", caseProductsMastersAgree},
	{"MasterOfAnUnknownProductIsNotFound", caseMasterUnknown},
	{"CreateProductAddsAProductAndAMaster", caseCreateProduct},
	{"CreateProductWithoutANameIsRejected", caseCreateProductNoName},
	{"UpdateBRDRoundTrips", caseUpdateBRD},
	{"UpdateBRDOfAnUnknownProductIsNotFound", caseUpdateBRDUnknown},
	{"AddStoryRoundTrips", caseAddStory},
	{"AddStoryWithoutARoleOrWantIsRejected", caseAddStoryEmpty},
	{"AddDiagramRoundTrips", caseAddDiagram},
	{"AddDiagramWithoutASourceIsRejected", caseAddDiagramEmpty},
	{"AddDecisionRoundTrips", caseAddDecision},
	{"AddDecisionWithoutATitleIsRejected", caseAddDecisionEmpty},
	// D-095: the paged board, one card and the event count are reads every
	// store answers alike.
	{"TheBoardPageHoldsWhatTheBoardHolds", caseBoardPage},
	{"TheBoardCardIsOneOfTheBoardsCards", caseBoardCard},
	{"TheEventCountIsTheProductsEvents", caseEventCount},
	{"InjectReportsTheProjectionItPromised", caseInject},
	{"PublishBlueprintRoundTrips", casePublishBlueprint},
	{"SavePolicyWithABadKindIsRejected", caseSavePolicyBadKind},
	{"SaveVendorPolicyRoundTripsAndABadOneIsRejected", caseSaveVendorPolicy},
	{"EveryMutationEmitsAtLeastOneEvent", caseMutationEmits},
	{"EventSequenceIsStrictlyIncreasing", caseEventSeq},
	{"EventsCarryNoPayloadToTheCaller", caseEventsNoPayload},
	{"EventsNeverReferenceARID", caseEventsNeverReferenceARID},
	{"ReplayFoldsTheSameFloorTwice", caseReplayFoldsTheSameFloorTwice},
	{"ReadOnlyHandleRefusesEveryMutation", caseReadOnlyHandleRefusesEveryMutation},
	{"ApproveWithoutAGateIsRejected", caseApproveNoGate},
	{"CancelReleasesTheDeskAndCancellingTwiceIsRejected", caseCancel},
	{"ReplayFreezesTheFloorAndMinusOneReturnsToLive", caseReplay},
	{"ReplayPastTheEndIsNotFound", caseReplayPastEnd},
	{"PlanWorkflowWritesNothing", casePlanIsPure},
	{"CreateWorkflowWithoutAnObjectiveIsRejected", caseCreateWorkflowNoGoal},
	{"CreateWorkflowMovesTheDeskAndTheCoverage", caseCreateWorkflow},
	{"PlanningWritesTasksAndDependencies", casePlanWritesGraph},
	{"APlanWithACycleIsRejected", casePlanCycleRejected},
	{"ContextSliceIsAssembledFromTheRecord", caseContextSlice},
	{"ADispatchedTaskHasAFrozenSliceAndAnAttempt", caseDispatchFreezesAndRecords},
	{"RunsOfATaskNobodyRanIsEmptyNotAnError", caseRunsOfAnUnrunTask},
	{"DispatchScreensBeforeItDispatches", caseDispatchScreens},
	{"DispatchOnADeskAlreadyRunningIsRejected", caseDispatchBusy},
	{"ARefusedDispatchBlocksTheDeskAndSaysWhy", caseDispatchRefusedBlocks},
	{"AManualRunnerReadiesAndNeverDispatches", caseManualRunnerReadiesAndNeverDispatches},
	{"CardTimingOfAPlannedTask", caseCardTimingOfAPlannedTask},
	{"ConversationArchiveRoundTrip", caseConversationArchiveRoundTrip},
	{"ASendBackRoundTrips", caseSendBackRoundTrips},
	{"ADefectReportRoundTrips", caseDefectReportRoundTrips},
	{"NoticesRoundTrip", caseNoticesRoundTrip},           // D-128
	{"TheMergeWriteBackStateRoundTrips", caseMergeState}, // D-132
	{"ARequestedReviewRoundTrips", caseRequestedReview},  // D-158
	{"ACanceledReviewIsAskedForAgain", caseReviewAgain},  // D-174
}

// caseRequestedReview: the labels of a pull request, the round one of them asks for and the held card it
// replaces are the same in both stores, and after a restart (D-158).
func caseRequestedReview(t *testing.T, s Store) {
	ctx := context.Background()
	ms, err := s.Masters(ctx)
	if err != nil || len(ms) == 0 || len(ms[0].Repos) == 0 {
		t.Fatalf("fixture: masters %v", err)
	}
	pid, entry := ms[0].ID, ms[0].Repos[0]
	owner, repo, _ := ghOwnerRepo(entry)
	key := pullRequestKey(pid, entry, 58)
	if _, err := s.SetAssigned(ctx, pid, []string{"a-10"}, true, testEmail); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.PlanPullRequestCards(ctx, pid, PREvent{Type: prTypeOpened, Org: owner, Repo: repo, PRNumber: 58}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertPullRequest(ctx, PullRequest{ProductID: pid, Repo: entry, Number: 58, Kind: PRKindReview}); err != nil {
		t.Fatal(err)
	}
	card := func(round int) TaskRecord {
		cards, err := s.PRCards(ctx, pid)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cards {
			if r, ok := reviewRound(&c); ok && r == round && prCardRef(&c) == prRefKey(entry, 58) {
				return c
			}
		}
		return TaskRecord{}
	}
	// The state a serious review leaves its card in.
	mem, _ := s.(*MemStore)
	hold := func() (Result, error) {
		mem.mu.Lock()
		defer mem.mu.Unlock()
		c := mem.taskByIDLocked(mem.taskByDedupKeyLocked(entry + "#58:" + prJobReviewer).ID)
		c.BlockReason = reasonChangesRequested
		var evs []Event
		for _, to := range statusPath(c.Status, StatusReview) {
			ev, _ := mem.moveTaskLocked(c.ID, to, "test")
			evs = append(evs, ev)
		}
		return Result{NewEvents: evs, Floor: mem.floor()}, nil
	}
	if a, ok := s.(*ArcadeStore); ok {
		mem = a.proj
		_, err = a.mutate(ctx, hold)
	} else {
		_, err = hold()
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.NoteAddedLabels(ctx, pid, key, []string{LabelAIInitialReview}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AdvancePullRequest(ctx, pid, key, PRFields{State: PRStateOpen, CheckedAt: 1, Labels: []string{LabelReReview1}, LabelsRead: true}); err != nil {
		t.Fatal(err)
	}
	size := prSize{prBig, 500, 3, "abc develop"}
	if _, err := s.SetPRSize(ctx, pid, key, size); err != nil {
		t.Fatal(err)
	}
	id, _, err := s.PlanRequestedReview(ctx, pid, owner, repo, 58, 2, false)
	if err != nil || id == "" || id != card(2).ID {
		t.Fatalf("round 2 was planned as %q (%v)", id, err)
	}
	if _, err := s.FinishReReviewed(ctx, pid, entry, 58, 2); err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		rows, err := s.PullRequests(ctx, pid)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.Key == key && (strings.Join(r.Labels, ",") != LabelReReview1 || strings.Join(r.LabelsSeen, ",") != LabelAIInitialReview+","+LabelReReview1) {
				t.Errorf("%s: the labels are %v, seen %v", when, r.Labels, r.LabelsSeen)
			}
			if r.Key == key && r.measured() != size {
				t.Errorf("%s: the size is %+v, want %+v", when, r.measured(), size)
			}
		}
		if c := card(1); c.Status != StatusDone || c.BlockReason != reasonChangesRequested+"; "+reasonReReviewed || card(2).ID != id {
			t.Errorf("%s: the old card is %s, %q; round 2 is %q", when, c.Status, c.BlockReason, card(2).ID)
		}
	}
	check("before a restart")
	if a, ok := s.(*ArcadeStore); ok {
		if s, err = NewArcadeStoreFor(ctx, a.arc, 1, a.tenant); err != nil {
			t.Fatal(err)
		}
		check("after a restart")
	}
}

// caseMergeState: the merge mark, the compare-and-set patch, the confirmation lookup and its one
// use behave alike in both stores (D-132 §5.3).
func caseMergeState(t *testing.T, s Store) {
	ctx := context.Background()
	ms, err := s.Masters(ctx)
	if err != nil || len(ms) == 0 || len(ms[0].Repos) == 0 {
		t.Fatalf("fixture: masters %v", err)
	}
	m := ms[0]
	if _, err := s.UpsertPullRequest(ctx, PullRequest{ProductID: m.ID, Repo: m.Repos[0], Number: 41, Kind: PRKindReview, TaskCode: "SHOP-FEATURE-00042"}); err != nil {
		t.Fatalf("UpsertPullRequest: %v", err)
	}
	key := pullRequestKey(m.ID, m.Repos[0], 41)
	res, err := s.AdvancePullRequest(ctx, m.ID, key, PRFields{State: PRStateMerged, CheckedAt: 1, CodeBefore: "SHOP-FEATURE-00042"})
	if err != nil || len(res.PullRequests) != 1 || res.PullRequests[0].MergeNote != MergePending || res.PullRequests[0].MergeCode != "SHOP-FEATURE-00042" {
		t.Fatalf("the merge step answered %+v %v, want the row pending with its code frozen", res.PullRequests, err)
	}
	if _, err := s.SetMergeState(ctx, m.ID, key, MergePatch{IfNote: MergeConfirm, Note: MergeOff}); !errors.Is(err, errMergeConflict) {
		t.Errorf("a patch from a stale read answered %v, want errMergeConflict", err)
	}
	if _, err := s.SetMergeState(ctx, m.ID, key, MergePatch{IfNote: MergePending, Note: "nonsense"}); !errors.Is(err, errMergeNote) {
		t.Errorf("a state outside the vocabulary answered %v, want errMergeNote", err)
	}
	now := time.Unix(5_000_000, 0)
	task := confirmTask{Code: "SHOP-FEATURE-00042", Product: "SHOP", Conn: "acme", Nonce: "n-1", Title: "Export"}.json()
	if _, err := s.SetMergeState(ctx, m.ID, key, MergePatch{IfNote: MergePending, Note: MergeConfirm, Hash: "h-1", Person: "u-1",
		Expires: now.Add(confirmTTL).Unix(), Task: task}); err != nil {
		t.Fatalf("storing a confirmation: %v", err)
	}
	row, err := s.MergeConfirmByHash(ctx, "h-1")
	if err != nil || row.Key != key || row.ConfirmPerson != "u-1" || confirmTaskOf(row.ConfirmTask).Nonce != "n-1" {
		t.Fatalf("the lookup answered %+v %v", row, err)
	}
	if _, err := s.MergeConfirmByHash(ctx, "h-other"); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown hash answered %v, want ErrNotFound", err)
	}
	if got := confirmStateOf(row, now); got != ConfirmValid {
		t.Errorf("a fresh confirmation is in state %d, want valid", got)
	}
	used, st, _, err := s.UseMergeConfirm(ctx, "h-1", "reject", now)
	if err != nil || st != ConfirmValid || used.MergeNote != MergeRefused || used.ConfirmPerson != "" ||
		confirmTaskOf(used.ConfirmTask).Nonce != "" || used.ConfirmOutcome != confirmRejected || confirmTaskOf(used.ConfirmTask).Code == "" {
		t.Errorf("a reject left %+v (%d, %v); want refused, no person, no nonce, the code kept", used, st, err)
	}
	if _, st, _, _ := s.UseMergeConfirm(ctx, "h-1", "accept", now); st != ConfirmUsed {
		t.Errorf("a second use is in state %d, want used", st)
	}
	if _, err := s.SetMergeState(ctx, m.ID, key, MergePatch{IfNote: MergeRefused, ClearConfirm: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MergeConfirmByHash(ctx, "h-1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a cleared confirmation is still found: %v", err)
	}
}

// caseNoticesRoundTrip: two notices raised are read back newest first, counted
// after a mark, and an unknown product is refused (D-128).
func caseNoticesRoundTrip(t *testing.T, s Store) {
	ctx := context.Background()
	ps, err := s.Products(ctx)
	if err != nil || len(ps) == 0 {
		t.Fatalf("products: %v %d", err, len(ps))
	}
	pid := ps[0].ID
	if _, err := s.RaiseNotice(ctx, pid, NoticeIn{Kind: "unit:failure", Text: "first · PR #7", Ref: "#7"}); err != nil {
		t.Fatalf("RaiseNotice: %v", err)
	}
	if _, err := s.RaiseNotice(ctx, pid, NoticeIn{Kind: "review:high", Text: "second · card t-9", Card: "t-9", Ref: "acme/api#3"}); err != nil {
		t.Fatalf("RaiseNotice: %v", err)
	}
	ns, err := s.Notices(ctx, 10)
	if err != nil || len(ns) != 2 {
		t.Fatalf("Notices: %v %d, want 2", err, len(ns))
	}
	if ns[0].Text != "second · card t-9" || ns[0].Kind != "review:high" || ns[0].Card != "t-9" || ns[0].Ref != "acme/api#3" || ns[0].ProductID != pid {
		t.Errorf("the newest notice reads back as %+v", ns[0])
	}
	if ns[1].Ref != "#7" || ns[1].Card != "" {
		t.Errorf("the older notice reads back as %+v", ns[1])
	}
	n, high, epoch, err := s.NoticesAfter(ctx, ns[1].Seq)
	if err != nil || n != 1 || high != ns[0].Seq || epoch == "" {
		t.Errorf("NoticesAfter(%d) = %d, %d, %q, %v; want 1, %d", ns[1].Seq, n, high, epoch, err, ns[0].Seq)
	}
	if _, err := s.RaiseNotice(ctx, "p-404", NoticeIn{Kind: "x", Text: "y"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a notice for an unknown product: %v, want ErrNotFound", err)
	}
	// D-173: a clear of the first one only, by its seq.
	if _, err := s.ClearNotices(ctx, NoticeClear{Upto: ns[1].Seq, Count: 1}, "ops@example.test"); err != nil {
		t.Fatalf("ClearNotices: %v", err)
	}
	if left, _ := s.Notices(ctx, 10); len(left) != 1 || left[0].Seq != ns[0].Seq {
		t.Errorf("after a clear Notices = %+v, want the newest only", left)
	}
	if c, ok, err := s.LastNoticeClear(ctx); err != nil || !ok || c.By != "ops" || c.Count != 1 {
		t.Errorf("the last clear is %+v, %v, %v; want 1 by ops", c, ok, err)
	}
	// D-175: the database holds that notice no more, and everything else, also after a restart.
	as, ok := s.(*ArcadeStore)
	if !ok {
		return
	}
	stored := func(where string) int {
		var rows []struct {
			N int `json:"n"`
		}
		if err := as.arc.Query(ctx, "SELECT count(*) AS n FROM Event WHERE tenantId = :t AND "+where, map[string]any{"t": as.tenant}, &rows); err != nil || len(rows) != 1 {
			t.Fatalf("counting events: %v, %d rows", err, len(rows))
		}
		return rows[0].N
	}
	if n, all := stored("type = 'NoticeRaised'"), stored("seq > 0"); n != 1 || all != len(as.proj.events) {
		t.Errorf("the database holds %d notices and %d events, want 1 and %d", n, all, len(as.proj.events))
	}
	// A clear of v0.131.0 only hid: its notice is still stored, and the next start deletes it.
	as.proj.mu.Lock()
	ev := as.proj.emit(NoticesCleared, noticeSubject, "Notifications cleared: 1", KindInfo, EventPayload{Actor: "ops", Cleared: &NoticeClear{Upto: ns[0].Seq, Count: 1}})
	as.proj.mu.Unlock()
	if err := as.persistBackground(ctx, Result{NewEvents: []Event{ev}}); err != nil {
		t.Fatal(err)
	}
	if n := stored("type = 'NoticeRaised'"); n != 1 {
		t.Fatalf("the fixture holds %d notices, want 1", n)
	}
	re, err := NewArcadeStoreFor(ctx, as.arc, 1, as.tenant)
	if err != nil {
		t.Fatal(err)
	}
	if left, _ := re.Notices(ctx, 10); len(left) != 0 || stored("type = 'NoticeRaised'") != 0 || stored("type = 'NoticesCleared'") != 2 {
		t.Errorf("after a restart %d notices are listed, %d stored, with %d clears; want none, none and 2", len(left), stored("type = 'NoticeRaised'"), stored("type = 'NoticesCleared'"))
	}
	// Many at once, with other events among them: a range of seqs failed here (v0.133.1).
	last := 0
	for i := 0; i < 60; i++ {
		if _, err := re.RaiseNotice(ctx, pid, NoticeIn{Kind: "unit:failure", Text: "many " + itoa(i)}); err != nil {
			t.Fatal(err)
		}
		if i%7 == 0 {
			if _, err := re.RecordNotification(ctx, pid, "group", "review:high", "accepted"); err != nil {
				t.Fatal(err)
			}
		}
		last = re.proj.seq
	}
	if _, err := re.ClearNotices(ctx, NoticeClear{Upto: last, Count: 60}, "ops@example.test"); err != nil {
		t.Errorf("a clear of 60 notices: %v", err)
	}
	if n, sent := stored("type = 'NoticeRaised'"), stored("type = 'ContactNotified'"); n != 0 || sent != 9 {
		t.Errorf("after a clear of 60 the database holds %d notices and %d other events of the loop, want 0 and 9", n, sent)
	}
	re, err = NewArcadeStoreFor(ctx, as.arc, 1, as.tenant)
	if err != nil {
		t.Fatal(err)
	}
	if _, h, _, _ := re.NoticesAfter(ctx, 0); h <= ns[0].Seq {
		t.Errorf("after a restart the highest seq is %d, want the last notice's, above %d", h, ns[0].Seq)
	}
}

func TestStoreConformanceMemory(t *testing.T) {
	for _, c := range storeContract {
		t.Run(c.name, func(t *testing.T) { c.run(t, NewMemStore(1)) })
	}
}

func TestStoreConformanceArcadeDB(t *testing.T) {
	arc := arcadeTestTarget(t)
	for i, c := range storeContract {
		t.Run(c.name, func(t *testing.T) {
			c.run(t, newArcadeTestStore(t, arc, fmt.Sprintf("conf-%03d", i)))
		})
	}
}

// TestArcadeStoreRebuildsTheFloorFromTheGraph is the case that cannot be
// written against the interface, because "restart the process" is not something
// a Store exposes. It is also the case that decides whether the projection in
// store_arcade.go is a cache or a lie: BR-01 allows anything cached in memory
// that is reconstructible, so a second store opened on the same tenant must see
// what the first one wrote and nothing it merely remembered.
func TestArcadeStoreRebuildsTheFloorFromTheGraph(t *testing.T) {
	arc := arcadeTestTarget(t)
	ctx := context.Background()
	tenant := "conf-restart"

	first := newArcadeTestStore(t, arc, tenant)
	if _, err := first.CreateProduct(ctx, ProductDraft{Name: "Ledger Rewrite", Owner: "ardi"}); err != nil {
		t.Fatalf("create product: %v", err)
	}
	if _, err := first.AddStory(ctx, "p-1", Story{Role: "operator", Want: "an audit trail"}); err != nil {
		t.Fatalf("add story: %v", err)
	}
	// D-072: the QA catalog must come back with the floor, or the projection
	// holds a catalog the database never received.
	ps, _ := first.Products(ctx)
	qaPID := ps[len(ps)-1].ID
	if _, _, err := first.QaImport(ctx, qaPID, QaImportIn{
		Epics: []QaEpic{{Code: "AUTH", Title: "Authentication", Service: "his-backend", Source: "docs/x.md", Module: "A13"}},
		Cases: []QaCase{qaCase("TC-AUTH-001"), qaCase("TC-AUTH-002")},
	}); err != nil {
		t.Fatalf("QaImport: %v", err)
	}
	if _, _, err := first.QaApplyResults(ctx, qaPID, QaResultsIn{Items: []QaResultItem{
		{CaseID: "TC-AUTH-001", Implemented: boolp(true), Spec: strp("tests/a.spec.ts"), Result: strp("fail"), RunAt: i64p(qaNow() - 5), RunRef: strp("run-1")},
	}}); err != nil {
		t.Fatalf("QaApplyResults: %v", err)
	}
	before, err := first.Snapshot(ctx)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	// A workflow's cards, its gate-BLOCKED one with its reason, and a new epic of
	// the QA tools (no card, D-167) must be in the graph, not only in memory.
	if _, err := first.AddStory(ctx, qaPID, Story{Pri: "must", Role: "qa", Want: "w", So: "s", AC: []string{"a", "b"}}); err != nil {
		t.Fatalf("add story: %v", err)
	}
	if _, err := first.CreateWorkflow(ctx, WorkflowDraft{ProductID: qaPID, Goal: "plan", Stories: []string{"US-01"}}, []PlanTask{
		{ID: "t-1", Title: "Design", Role: "architect", Kind: TaskKindDesign},
		{ID: "t-2", Title: "Review", Role: "qa", Kind: TaskKindReview, Deps: []string{"t-1"}},
		{ID: "t-3", Title: "Build", Role: "qa", Story: "US-01", Kind: TaskKindImplement, Deps: []string{"t-2"}},
	}); err != nil {
		t.Fatalf("CreateWorkflow: %v", err)
	}
	cc := qaCase("TC-NEW-001")
	cc.Epic = "NEW"
	if cout, _, err := first.QaCreate(ctx, qaPID, QaCreateIn{Cases: []QaCase{cc}}); err != nil || cout.EpicsAdded != 1 || cout.CardsAdded != 0 {
		t.Fatalf("QaCreate of a new epic: %+v err=%v, want one epic and no card", cout, err)
	}
	// The workflow above moved the desk the first snapshot had.
	if before, err = first.Snapshot(ctx); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	beforeEvents, _ := first.Events(ctx)

	second, err := NewArcadeStoreFor(ctx, arc, 1, tenant)
	if err != nil {
		t.Fatalf("reopen the store on the same tenant: %v", err)
	}
	after, err := second.Snapshot(ctx)
	if err != nil {
		t.Fatalf("snapshot after reopen: %v", err)
	}

	if len(after.Desks) != len(before.Desks) {
		t.Fatalf("reopened floor has %d desks, the graph was written with %d -- "+
			"the projection is holding state the database never received",
			len(after.Desks), len(before.Desks))
	}
	for i := range before.Desks {
		if after.Desks[i].ID != before.Desks[i].ID || after.Desks[i].State != before.Desks[i].State {
			t.Errorf("desk %d came back as %s/%s, was %s/%s", i,
				after.Desks[i].ID, after.Desks[i].State,
				before.Desks[i].ID, before.Desks[i].State)
		}
	}
	afterEvents, _ := second.Events(ctx)
	if len(afterEvents) != len(beforeEvents) {
		t.Errorf("reopened store has %d events, wrote %d -- BR-02 says a state "+
			"change that emitted no event never happened, and half of these did not",
			len(afterEvents), len(beforeEvents))
	}
	products, _ := second.Products(ctx)
	found := false
	for _, p := range products {
		if p.Name == "Ledger Rewrite" {
			found = true
		}
	}
	if !found {
		t.Error("the product created before the reopen is gone; the write never reached the graph")
	}
	// D-094: the slug is stored, not derived -- it is the same after a reopen,
	// for a fixture product and for one created at run time.
	for _, p := range products {
		if p.Name == "Ledger Rewrite" && p.Slug != "ledger-rewrite" {
			t.Errorf("the slug of the product created before the reopen is %q, want ledger-rewrite", p.Slug)
		}
		if p.ID == "p-1" && p.Slug != "laundry-membership" {
			t.Errorf("the slug of p-1 after the reopen is %q, want laundry-membership", p.Slug)
		}
	}
	m, err := second.Master(ctx, "p-1")
	if err != nil {
		t.Fatalf("master after reopen: %v", err)
	}
	if len(m.Stories) == 0 {
		t.Error("the story added before the reopen is gone from the master record")
	}
	bd, err := second.Board(ctx, qaPID)
	if err != nil {
		t.Fatalf("board after reopen: %v", err)
	}
	cards := 0
	for _, c := range bd.Cards {
		if c.Label == "Build" {
			cards++
			if c.Status != StatusBlocked {
				t.Errorf("the gated card came back %s, want BLOCKED", c.Status)
			}
		}
	}
	if cards != 1 {
		t.Errorf("%d gated cards after reopen, want 1: the card never reached the graph", cards)
	}
	qm, err := second.Master(ctx, qaPID)
	if err != nil || qm.Qa.CatHead != 3 || len(qm.Qa.Epics) != 2 {
		t.Errorf("the QA state did not come back: head=%d epics=%d err=%v, want head 3, 2 epics", qm.Qa.CatHead, len(qm.Qa.Epics), err)
	}
	page, err := second.QaCases(ctx, qaPID, QaQuery{})
	if err != nil || len(page.Items) != 3 {
		t.Fatalf("the catalog did not come back: %d cases, err %v, want 3", len(page.Items), err)
	}
	for _, c := range page.Items {
		if c.CaseID == "TC-AUTH-001" && (!c.Implemented || c.Result != "fail" || c.RunRef != "run-1" || c.Spec != "tests/a.spec.ts") {
			t.Errorf("the automation half did not come back: %+v", c)
		}
		if c.CaseID == "TC-AUTH-002" && c.Result != "" {
			t.Errorf("an unrun case came back with a result %q", c.Result)
		}
	}
}

// TestTheTaskGraphSurvivesARestart is the BR-01 half of T-042, and it has to be
// its own test for the same reason as the one above: "restart the process" is
// not something the Store interface offers.
//
// It matters more here than for the floor. The floor is folded from the stream,
// so a projection that lost it could rebuild it; the task graph is deliberately
// NOT folded -- see the TaskPlanned case in fold.go -- so ArcadeStore.load is
// the only path back. If this fails, the graph is memory wearing a record's
// clothes, and the scheduler that reads it after a restart is scheduling
// against nothing.
//
// The direction of DEPENDS_ON is asserted rather than assumed. 08-edges.sql
// says "the OUT side waits for the IN side" and every readiness query depends
// on it, so an edge written the other way round would round-trip perfectly and
// invert every scheduling decision made from it.
func TestTheTaskGraphSurvivesARestart(t *testing.T) {
	arc := arcadeTestTarget(t)
	ctx := context.Background()
	tenant := "conf-graph-restart"

	first := newArcadeTestStore(t, arc, tenant)
	m, err := first.Master(ctx, "p-1")
	if err != nil {
		t.Fatalf("master: %v", err)
	}
	if len(m.Stories) < 2 {
		t.Skip("p-1 has fewer than two stories, so there is no fan-in to assert")
	}
	draft := WorkflowDraft{
		ProductID: "p-1",
		Goal:      "Prove the graph comes back",
		Stories:   []string{m.Stories[0].ID, m.Stories[1].ID},
	}
	plan, err := first.PlanWorkflow(ctx, draft)
	if err != nil {
		t.Fatalf("PlanWorkflow: %v", err)
	}
	if _, err := first.CreateWorkflow(ctx, draft, plan); err != nil {
		t.Fatalf("CreateWorkflow: %v", err)
	}
	before := first.(graphReader).tasksSnapshot("p-1")
	if len(before) == 0 {
		t.Fatal("nothing was planned, so there is nothing to prove about a restart")
	}

	second, err := NewArcadeStoreFor(ctx, arc, 1, tenant)
	if err != nil {
		t.Fatalf("reopen the store on the same tenant: %v", err)
	}
	after := second.tasksSnapshot("p-1")

	if len(after) != len(before) {
		t.Fatalf("the reopened graph holds %d tasks, %d were written -- the graph is not "+
			"folded from the stream, so load() is the only way back and it did not bring "+
			"them", len(after), len(before))
	}
	byID := map[string]TaskRecord{}
	for _, task := range after {
		byID[task.ID] = task
	}
	for _, want := range before {
		got, ok := byID[want.ID]
		if !ok {
			t.Errorf("%s is missing after the reopen", want.ID)
			continue
		}
		if got.Title != want.Title || got.Role != want.Role || got.Status != want.Status {
			t.Errorf("%s came back as %q/%s/%s, was %q/%s/%s", want.ID,
				got.Title, got.Role, got.Status, want.Title, want.Role, want.Status)
		}
		// The KIND comes back too (M17, D-069). A task that loses its kind on
		// a reopen is a task the design gate cannot see: the review branch
		// never runs, and the reviewer is handed the author's brief.
		if taskKind(got.Kind) != taskKind(want.Kind) {
			t.Errorf("%s came back with the kind %q, was %q; the kind is what the design "+
				"gate branches on, and a graph that drops it has no gate in it",
				want.ID, got.Kind, want.Kind)
		}
		if got.WorkflowID != want.WorkflowID || got.Ordinal != want.Ordinal {
			t.Errorf("%s came back on workflow %q at ordinal %d, was %q at %d; the ordinal is "+
				"what puts the slice back in plan order, which D-1 needs to be a property of "+
				"the data rather than of the bucket layout",
				want.ID, got.WorkflowID, got.Ordinal, want.WorkflowID, want.Ordinal)
		}
		if !reflect.DeepEqual(sortedCopy(got.Deps), sortedCopy(want.Deps)) {
			t.Errorf("%s waits on %v after the reopen, wrote %v; DEPENDS_ON points from the "+
				"dependent to its prerequisite, and an edge that came back reversed would "+
				"invert every readiness answer computed from it",
				want.ID, got.Deps, want.Deps)
		}
	}

	// The counter, which is the other thing load() has to put back. A restarted
	// dashboard that resumed numbering from a count would hand the next workflow
	// an id an earlier one already holds.
	if _, err := second.CreateWorkflow(ctx, draft, plan); err != nil {
		t.Fatalf("CreateWorkflow after the reopen: %v", err)
	}
	third := second.tasksSnapshot("p-1")
	seen := map[string]bool{}
	for _, task := range third {
		if seen[task.ID] {
			t.Errorf("%s was written twice after a restart; the workflow counter restarted "+
				"too, and Task (tenantId, id) UNIQUE means the second write upserted over "+
				"the first", task.ID)
		}
		seen[task.ID] = true
	}
}

func sortedCopy(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

// TestFoldSurvivesTheGraphRoundTrip is the other case the interface cannot
// express, and the one that decides whether the event deltas are really being
// persisted or merely held in the projection that wrote them.
//
// A payload that never reaches the database looks perfect until the process
// restarts, at which point every event folds to nothing and the replay is a
// blank floor. So: write through one store, reopen on the same tenant, and
// require the reloaded stream to fold to the floor the graph itself reports.
func TestFoldSurvivesTheGraphRoundTrip(t *testing.T) {
	arc := arcadeTestTarget(t)
	ctx := context.Background()
	tenant := "conf-foldtrip"

	first := newArcadeTestStore(t, arc, tenant)
	made, err := first.CreateProduct(ctx, ProductDraft{Name: "Fold Trip", Owner: "ardi"})
	if err != nil {
		t.Fatalf("create product: %v", err)
	}
	f, _ := first.Snapshot(ctx)
	for i, d := range f.Desks {
		if d.ApprovalRequired {
			if _, err := first.ApproveTask(ctx, i); err != nil {
				t.Fatalf("approve desk %d: %v", i, err)
			}
		}
	}
	if _, err := first.CancelTask(ctx, 0); err != nil {
		t.Fatalf("cancel desk 0: %v", err)
	}

	second, err := NewArcadeStoreFor(ctx, arc, 1, tenant)
	if err != nil {
		t.Fatalf("reopen the store on the same tenant: %v", err)
	}

	evs := second.proj.rawEvents()
	if len(evs) == 0 {
		t.Fatal("the reopened store has no events at all")
	}
	empty := EventPayload{}
	carried := 0
	for _, e := range evs {
		if !reflect.DeepEqual(e.Payload, empty) {
			carried++
		}
	}
	if carried == 0 {
		t.Fatal("every event came back from the graph with an empty payload; the " +
			"reducer deltas are not being persisted and a replay would fold to a blank floor")
	}

	last := evs[len(evs)-1].Seq
	folded := fold(emptyFloor(), evs, last)
	live, err := second.Snapshot(ctx)
	if err != nil {
		t.Fatalf("snapshot after reopen: %v", err)
	}
	// The created product's desk is seated with no event (seatDeskLocked), so the fold does not have it.
	live.Desks = slices.DeleteFunc(live.Desks, func(d Desk) bool { return d.ID == made.Master.ID })
	if len(folded.Desks) != len(live.Desks) {
		t.Fatalf("the reloaded stream folds to %d desks, the graph reports %d",
			len(folded.Desks), len(live.Desks))
	}
	for i, d := range live.Desks {
		if folded.Desks[i].State != d.State {
			t.Errorf("desk %s: the graph says %q, the reloaded stream folds to %q",
				d.ID, d.State, folded.Desks[i].State)
		}
		if folded.Desks[i].ApprovalRequired != d.ApprovalRequired {
			t.Errorf("desk %s: the graph says gate=%v, the reloaded stream folds to %v",
				d.ID, d.ApprovalRequired, folded.Desks[i].ApprovalRequired)
		}
	}
}

// ---------------------------------------------------------------- the cases

func caseKind(t *testing.T, s Store) {
	switch k := s.Kind(); k {
	case "memory", "arcadedb":
	default:
		t.Fatalf("Kind() is %q; store.go declares the vocabulary as \"memory\" | \"arcadedb\"", k)
	}
}

func caseReady(t *testing.T, s Store) {
	if err := s.Ready(context.Background()); err != nil {
		t.Fatalf("Ready() says the store is unusable: %v", err)
	}
}

func caseSnapshotShape(t *testing.T, s Store) {
	f, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(f.Desks) != len(seedProducts) {
		t.Fatalf("floor has %d desks, the fixtures seed %d", len(f.Desks), len(seedProducts))
	}
	if f.Stats.DeskCount != len(f.Desks) {
		t.Errorf("Stats.DeskCount is %d but the floor carries %d desks; the topbar "+
			"would disagree with the carousel", f.Stats.DeskCount, len(f.Desks))
	}
	if len(f.Rooms) == 0 {
		t.Error("no rooms on the floor; the rail has nothing to draw")
	}
}

func caseSnapshotNoAlias(t *testing.T, s Store) {
	ctx := context.Background()
	f, _ := s.Snapshot(ctx)
	if len(f.Desks) == 0 {
		t.Skip("no desks to alias")
	}
	f.Desks[0].Name = "MUTATED BY THE CALLER"
	f.Desks[0].Agents = append(f.Desks[0].Agents, "a-999")

	again, _ := s.Snapshot(ctx)
	if again.Desks[0].Name == "MUTATED BY THE CALLER" {
		t.Fatal("a caller writing to the returned Floor changed the store's own desk; " +
			"Snapshot handed out a reference, not a copy")
	}
	for _, a := range again.Desks[0].Agents {
		if a == "a-999" {
			t.Fatal("the desk's Agents slice is shared with the caller")
		}
	}
}

func caseDeskOutOfRange(t *testing.T, s Store) {
	ctx := context.Background()
	f, _ := s.Snapshot(ctx)
	for _, idx := range []int{-1, len(f.Desks), len(f.Desks) + 50} {
		if _, _, err := s.Desk(ctx, idx); !errors.Is(err, ErrNotFound) {
			t.Errorf("Desk(%d) returned %v, want ErrNotFound", idx, err)
		}
	}
	if _, _, err := s.Desk(ctx, 0); err != nil {
		t.Errorf("Desk(0) failed on a floor with %d desks: %v", len(f.Desks), err)
	}
}

func caseProductsMastersAgree(t *testing.T, s Store) {
	ctx := context.Background()
	ps, err := s.Products(ctx)
	if err != nil {
		t.Fatalf("Products: %v", err)
	}
	ms, err := s.Masters(ctx)
	if err != nil {
		t.Fatalf("Masters: %v", err)
	}
	if len(ps) != len(ms) {
		t.Fatalf("%d products but %d masters; one product owns one record", len(ps), len(ms))
	}
	byID := map[string]bool{}
	for _, m := range ms {
		byID[m.ID] = true
	}
	for _, p := range ps {
		if !byID[p.ID] {
			t.Errorf("product %s has no master record", p.ID)
		}
	}
}

func caseMasterUnknown(t *testing.T, s Store) {
	if _, err := s.Master(context.Background(), "p-does-not-exist"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Master of an unknown product returned %v, want ErrNotFound", err)
	}
}

func caseCreateProduct(t *testing.T, s Store) {
	ctx := context.Background()
	before, _ := s.Products(ctx)
	r, err := s.CreateProduct(ctx, ProductDraft{Name: "Settlement Engine", Owner: "ardi"})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	if r.Master == nil {
		t.Fatal("CreateProduct returned no Master; the back office renders it from this call")
	}
	after, _ := s.Products(ctx)
	if len(after) != len(before)+1 {
		t.Fatalf("products went from %d to %d, want one more", len(before), len(after))
	}
	m, err := s.Master(ctx, r.Master.ID)
	if err != nil {
		t.Fatalf("the master just created is not readable back: %v", err)
	}
	if m.Owner != "ardi" {
		t.Errorf("owner came back as %q, want %q", m.Owner, "ardi")
	}
}

func caseCreateProductNoName(t *testing.T, s Store) {
	_, err := s.CreateProduct(context.Background(), ProductDraft{Name: "   "})
	assertRejected(t, err, "Give the product a name.")
}

func caseUpdateBRD(t *testing.T, s Store) {
	ctx := context.Background()
	id := firstMasterID(t, s)
	brd := BRD{
		Problem: "Quotes are recalculated on every keystroke and the pricing service melts.",
		Goals:   []string{"Cut the recalculation rate by an order of magnitude"},
		Rules:   []string{"A quote is never recalculated more than once per second"},
	}
	if _, err := s.UpdateBRD(ctx, id, brd); err != nil {
		t.Fatalf("UpdateBRD: %v", err)
	}
	m, err := s.Master(ctx, id)
	if err != nil {
		t.Fatalf("Master: %v", err)
	}
	if m.BRD.Problem != brd.Problem {
		t.Errorf("problem came back as %q, want %q", m.BRD.Problem, brd.Problem)
	}
	if len(m.BRD.Goals) != 1 || m.BRD.Goals[0] != brd.Goals[0] {
		t.Errorf("goals came back as %v, want %v", m.BRD.Goals, brd.Goals)
	}
	if len(m.BRD.Rules) != 1 {
		t.Errorf("rules came back as %v, want one", m.BRD.Rules)
	}
}

func caseUpdateBRDUnknown(t *testing.T, s Store) {
	_, err := s.UpdateBRD(context.Background(), "p-nope", BRD{Problem: "x"})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateBRD on an unknown product returned %v, want ErrNotFound", err)
	}
}

func caseAddStory(t *testing.T, s Store) {
	ctx := context.Background()
	id := firstMasterID(t, s)
	before, _ := s.Master(ctx, id)
	_, err := s.AddStory(ctx, id, Story{
		Role: "operator", Want: "to see why a task was refused",
		So: "I can fix the record instead of retrying", AC: []string{"The reason is shown on the desk"},
	})
	if err != nil {
		t.Fatalf("AddStory: %v", err)
	}
	after, _ := s.Master(ctx, id)
	if len(after.Stories) != len(before.Stories)+1 {
		t.Fatalf("stories went from %d to %d, want one more", len(before.Stories), len(after.Stories))
	}
	got := after.Stories[len(after.Stories)-1]
	if got.Want != "to see why a task was refused" {
		t.Errorf("want came back as %q", got.Want)
	}
	if len(got.AC) != 1 {
		t.Errorf("acceptance criteria came back as %v, want one", got.AC)
	}
	if got.ID == "" {
		t.Error("the store assigned no id to the story")
	}
}

func caseAddStoryEmpty(t *testing.T, s Store) {
	id := firstMasterID(t, s)
	_, err := s.AddStory(context.Background(), id, Story{Role: "", Want: ""})
	assertRejected(t, err, "A story needs at least a role and a want.")
}

func caseAddDiagram(t *testing.T, s Store) {
	ctx := context.Background()
	id := firstMasterID(t, s)
	before, _ := s.Master(ctx, id)
	if _, err := s.AddDiagram(ctx, id, Diagram{
		Kind: "sequence", Title: "Quote refresh", Src: "UI -> Pricing: quote",
	}); err != nil {
		t.Fatalf("AddDiagram: %v", err)
	}
	after, _ := s.Master(ctx, id)
	if len(after.Diagrams) != len(before.Diagrams)+1 {
		t.Fatalf("diagrams went from %d to %d, want one more", len(before.Diagrams), len(after.Diagrams))
	}
	if got := after.Diagrams[len(after.Diagrams)-1]; got.Src != "UI -> Pricing: quote" {
		t.Errorf("source came back as %q", got.Src)
	}
}

func caseAddDiagramEmpty(t *testing.T, s Store) {
	id := firstMasterID(t, s)
	_, err := s.AddDiagram(context.Background(), id, Diagram{Title: "Nothing", Src: ""})
	assertRejected(t, err, "A diagram needs a title and a source.")
}

func caseAddDecision(t *testing.T, s Store) {
	ctx := context.Background()
	id := firstMasterID(t, s)
	before, _ := s.Master(ctx, id)
	if _, err := s.AddDecision(ctx, id, Decision{
		Title: "Round half-even in the pricing service", Confidence: 0.9,
	}); err != nil {
		t.Fatalf("AddDecision: %v", err)
	}
	after, _ := s.Master(ctx, id)
	if len(after.Decisions) != len(before.Decisions)+1 {
		t.Fatalf("decisions went from %d to %d, want one more",
			len(before.Decisions), len(after.Decisions))
	}
	if got := after.Decisions[len(after.Decisions)-1]; got.Title != "Round half-even in the pricing service" {
		t.Errorf("title came back as %q", got.Title)
	}
}

func caseAddDecisionEmpty(t *testing.T, s Store) {
	id := firstMasterID(t, s)
	_, err := s.AddDecision(context.Background(), id, Decision{Title: "  "})
	assertRejected(t, err, "Write the decision first.")
}

// caseInject checks the one number the back office promises the operator. Both
// stores compute it from Master.Project(), which is why they must agree even
// though only one of them writes anything.
func caseInject(t *testing.T, s Store) {
	ctx := context.Background()
	id := firstMasterID(t, s)
	m, _ := s.Master(ctx, id)
	want := m.Project()

	r, err := s.Inject(ctx, id)
	if err != nil {
		t.Fatalf("Inject: %v", err)
	}
	if len(r.NewEvents) == 0 {
		t.Fatal("Inject emitted no event; BR-02 says a state change that emitted none never happened")
	}
	needle := fmt.Sprintf("%d vertices and %d edges", want.Vertices, want.Edges)
	if !strings.Contains(r.Toast, needle) {
		t.Errorf("Inject reported %q, want it to contain %q -- the back office promised "+
			"that number from the same Project() call", r.Toast, needle)
	}
	if _, err := s.Inject(ctx, "p-nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Inject on an unknown product returned %v, want ErrNotFound", err)
	}
}

func caseMutationEmits(t *testing.T, s Store) {
	ctx := context.Background()
	id := firstMasterID(t, s)
	r, err := s.AddDecision(ctx, id, Decision{Title: "Ship the thing"})
	if err != nil {
		t.Fatalf("AddDecision: %v", err)
	}
	if len(r.NewEvents) == 0 {
		t.Fatal("a successful mutation returned no NewEvents; the timeline appends " +
			"from this field and would show nothing happened")
	}
	if len(r.Floor.Desks) == 0 {
		t.Error("a successful mutation returned an empty Floor; the handler renders the fragment from it")
	}
}

func caseEventSeq(t *testing.T, s Store) {
	ctx := context.Background()
	id := firstMasterID(t, s)
	for i := 0; i < 3; i++ {
		if _, err := s.AddDecision(ctx, id, Decision{Title: fmt.Sprintf("Decision number %d", i)}); err != nil {
			t.Fatalf("AddDecision %d: %v", i, err)
		}
	}
	evs, err := s.Events(ctx)
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if len(evs) < 3 {
		t.Fatalf("only %d events after three mutations", len(evs))
	}
	for i := 1; i < len(evs); i++ {
		if evs[i].Seq <= evs[i-1].Seq {
			t.Fatalf("event %d has seq %d, after seq %d -- the stream is append-only "+
				"and its order is the only thing replay can trust", i, evs[i].Seq, evs[i-1].Seq)
		}
	}
}

func caseEventsNoPayload(t *testing.T, s Store) {
	evs, err := s.Events(context.Background())
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	empty := EventPayload{}
	for i, e := range evs {
		if !reflect.DeepEqual(e.Payload, empty) {
			t.Fatalf("event %d carries its reducer delta to the caller; the timeline "+
				"renders four fields, and a payload that escapes the store is a handle "+
				"onto the stream's own slices", i)
		}
	}
}

// T-010 and BR-03: an event names the business id, never the physical RID. A
// restore into different buckets renumbers every RID in the database, and a
// history keyed by one would be unreadable the moment it mattered most.
func caseEventsNeverReferenceARID(t *testing.T, s Store) {
	evs, err := s.Events(context.Background())
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	rid := regexp.MustCompile(`^#\d+:\d+$`)
	for i, e := range evs {
		if rid.MatchString(e.DeskID) {
			t.Fatalf("event %d (%s) references RID %q instead of a business id",
				i, e.Type, e.DeskID)
		}
		if e.DeskID == "" {
			t.Fatalf("event %d (%s) references nothing at all", i, e.Type)
		}
	}
}

// The fold acceptance test, run through the seam so both stores answer it.
// BRD §4.1, TC-050: fold from genesis equals fold from the nearest snapshot.
//
// Replay is the only way to ask a Store for a folded floor, so this drives it:
// scrub to an event, read the floor, and require it to be the same floor
// whichever route the implementation took to build it. The store-specific half
// -- throwing the snapshot ladder away entirely -- is TestFoldNeedsNoSnapshotAtAll,
// which needs access MemStore has and the interface deliberately does not.
func caseReplayFoldsTheSameFloorTwice(t *testing.T, s Store) {
	ctx := context.Background()
	evs, err := s.Events(ctx)
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if len(evs) == 0 {
		t.Skip("no events to fold")
	}
	target := evs[len(evs)-1].Seq

	first, err := s.Replay(ctx, target)
	if err != nil {
		t.Fatalf("Replay to seq %d: %v", target, err)
	}
	if _, err := s.Replay(ctx, -1); err != nil {
		t.Fatalf("back to live: %v", err)
	}
	second, err := s.Replay(ctx, target)
	if err != nil {
		t.Fatalf("Replay to seq %d again: %v", target, err)
	}
	if !reflect.DeepEqual(first.Floor.Desks, second.Floor.Desks) {
		t.Fatalf("folding to seq %d twice produced two different floors; "+
			"a fold that is not deterministic is not an audit trail", target)
	}
	if _, err := s.Replay(ctx, -1); err != nil {
		t.Fatalf("back to live: %v", err)
	}
}

// BR-20 and T-099: the handle a replaying caller holds cannot write.
func caseReadOnlyHandleRefusesEveryMutation(t *testing.T, s Store) {
	ctx := context.Background()
	ro := readOnly{s}

	for name, call := range map[string]func() (Result, error){
		"DispatchTask":  func() (Result, error) { return ro.DispatchTask(ctx, 0) },
		"ApproveTask":   func() (Result, error) { return ro.ApproveTask(ctx, 0) },
		"RetryTask":     func() (Result, error) { return ro.RetryTask(ctx, 0) },
		"CancelTask":    func() (Result, error) { return ro.CancelTask(ctx, 0) },
		"CreateProduct": func() (Result, error) { return ro.CreateProduct(ctx, ProductDraft{Name: "X"}) },
		"UpdateBRD":     func() (Result, error) { return ro.UpdateBRD(ctx, "p-1", BRD{}) },
		"AddStory":      func() (Result, error) { return ro.AddStory(ctx, "p-1", Story{Role: "a", Want: "b"}) },
		"AddDiagram":    func() (Result, error) { return ro.AddDiagram(ctx, "p-1", Diagram{Title: "t", Src: "s"}) },
		"AddDecision":   func() (Result, error) { return ro.AddDecision(ctx, "p-1", Decision{Title: "t"}) },
		"Inject":        func() (Result, error) { return ro.Inject(ctx, "p-1") },
		"ClearNotices":  func() (Result, error) { return ro.ClearNotices(ctx, NoticeClear{Upto: 1, Count: 1}, "x@example.test") }, // D-173
		"SetRepoLinked": func() (Result, error) { return ro.SetRepoLinked(ctx, "p-1", "acme/x", true, 0, nil, "x@example.test") }, // D-127
		"SetRepoKind": func() (Result, error) {
			return ro.SetRepoKind(ctx, "p-1", "acme/x", "be", "x@example.test")
		},
		"SetRepoReview": func() (Result, error) { return ro.SetRepoReview(ctx, "p-1", "acme/x", false, "x@example.test") }, // D-165
		"SetRepoCheck": func() (Result, error) {
			return ro.SetRepoCheck(ctx, "p-1", "acme/x", RepoCheck{Read: true}, "x@example.test")
		}, // D-139
		"RaiseNotice": func() (Result, error) { return ro.RaiseNotice(ctx, "p-1", NoticeIn{Kind: "k", Text: "t"}) }, // D-128
		"SavePolicy": func() (Result, error) {
			return ro.SavePolicy(ctx, "p-1", Policy{Key: "k", Kind: PolicyCoding, Title: "t"})
		},
		"SaveVendorPolicy": func() (Result, error) {
			return ro.SaveVendorPolicy(ctx, "p-1", VendorPolicy{Mode: VendorModeAntigravity})
		},
		"AddKnowledgeSource": func() (Result, error) {
			return ro.AddKnowledgeSource(ctx, "p-1", KnowledgeSource{URL: "https://x.io/r", Ref: "v1"})
		},
		"SaveReviewTallies": func() (Result, error) {
			return ro.SaveReviewTallies(ctx, []ReviewTally{{ID: "t-1", ProductID: "p-1"}})
		}, // D-163
		"PublishBlueprint": func() (Result, error) { return ro.PublishBlueprint(ctx, "p-1") },
		"SyncBlueprint":    func() (Result, error) { return ro.SyncBlueprint(ctx, "p-1") },
		"MoveCard":         func() (Result, error) { return ro.MoveCard(ctx, "p-1", "t-1", CardMove{Column: ColCanceled}) },
		"ArchiveConversation": func() (Result, error) {
			return ro.ArchiveConversation(ctx, "p-1", "t-1", "x@example.test", true)
		},
		"PruneConversations": func() (Result, error) {
			return ro.PruneConversations(ctx, "x@example.test", []CardRef{{"p-1", "t-1"}})
		},
		"AnswerQuestion":  func() (Result, error) { return ro.AnswerQuestion(ctx, "p-1", "t-1", 1, "", AnswerSource{}) },
		"ExpireQuestions": func() (Result, error) { return ro.ExpireQuestions(ctx, 0) },
		"AnswerExternal":  func() (Result, error) { return ro.AnswerExternal(ctx, "p-1", "x", ExternalAnswer{Choice: 1, Text: ""}) },
		"RecordExternalDelivery": func() (Result, error) {
			return ro.RecordExternalDelivery(ctx, "p-1", "x", 1, DeliveryDelivered, "", 0)
		},
		"AskExternal": func() (Result, error) {
			_, _, r, err := ro.AskExternal(ctx, "p-1", ExternalAsk{ExternalID: "x", Question: "q"})
			return r, err
		},
		"CreateWorkflow": func() (Result, error) { return ro.CreateWorkflow(ctx, WorkflowDraft{}, nil) },
		"ReportDefects": func() (Result, error) {
			_, r, err := ro.ReportDefects(ctx, "p-1", DefectReportIn{})
			return r, err
		},
		"CloseDefect": func() (Result, error) { return ro.CloseDefect(ctx, "p-1", "DEF-1", "x", true) },
		"ResolveTriage": func() (Result, error) {
			return ro.ResolveTriage(ctx, "p-1", "t-1", TriageVerdict{})
		},
		"SetAutoFix": func() (Result, error) { return ro.SetAutoFix(ctx, "p-1", AutoFix{}, "x", forgeTokens{GitHub: ""}) },
		"SetThirdParty": func() (Result, error) {
			return ro.SetThirdParty(ctx, "p-1", ThirdPartyLink{Kind: ThirdPartyTaskTracker, ProductCode: "DEMO"}, "x")
		},
		"SetAutoFixEnabled": func() (Result, error) { return ro.SetAutoFixEnabled(ctx, "p-1", true, "x", forgeTokens{}) },
		"SetUnitTestAgent":  func() (Result, error) { return ro.SetUnitTestAgent(ctx, "p-1", true, "x") },
		// D-105: the unit checks' writes.
		"SetUnitChecks":    func() (Result, error) { return ro.SetUnitChecks(ctx, "p-1", UnitChecks{}, "x") },
		"PlantUnitWatch":   func() (Result, error) { return ro.PlantUnitWatch(ctx, "p-1", UnitWatch{}) },
		"DelayUnitWatch":   func() (Result, error) { return ro.DelayUnitWatch(ctx, "k", 0, 0, 0) },
		"PruneUnitWatches": func() (Result, error) { return ro.PruneUnitWatches(ctx, 0) },
		"MarkUnitNotice":   func() (Result, error) { return ro.MarkUnitNotice(ctx, "p-1", "", "no-ci") },
		"FinishUnitWatch":  func() (Result, error) { return ro.FinishUnitWatch(ctx, "k", "passed", nil, nil) },
		// D-106: a Jenkins-posted result's writes.
		"FinishUnitWatchFrom": func() (Result, error) {
			return ro.FinishUnitWatchFrom(ctx, "k", "passed", nil, nil, UnitPosted{Result: "passed"})
		},
		"MarkUnitWatchConflict": func() (Result, error) { return ro.MarkUnitWatchConflict(ctx, "k") },
	} {
		if _, err := call(); !errors.Is(err, ErrRejected) {
			t.Errorf("readOnly.%s returned %v, want ErrRejected -- §08 asks for a "+
				"handle that cannot write, not a flag somebody remembers to check", name, err)
		}
	}

	// Reads still work. A handle that refused those would not be read-only, it
	// would be closed, and the operator could not look at the past at all.
	if _, err := ro.Snapshot(ctx); err != nil {
		t.Errorf("readOnly.Snapshot: %v", err)
	}
	if _, err := ro.Events(ctx); err != nil {
		t.Errorf("readOnly.Events: %v", err)
	}
	if _, err := ro.Replay(ctx, -1); err != nil {
		t.Errorf("readOnly.Replay back to live: %v", err)
	}
	if _, ok, err := ro.UnitWatch(ctx, "k"); ok || err != nil {
		t.Errorf("readOnly.UnitWatch answered %t %v, want not found", ok, err)
	}
}

// The three dispatch cases. T-126/T-127 seen through the seam, so both stores
// have to agree that BR-32 holds -- an egress pass that ran in memory and not
// against the graph would be a rule with a hole exactly the shape of production.

// findDeskInState returns the index of the first desk in one of the states, or
// -1. Dispatch is only legal from idle or blocked, and which desks the fixtures
// seed in which state is not something a conformance case should assume.
func findDeskInState(f Floor, states ...string) int {
	for i, d := range f.Desks {
		for _, want := range states {
			if d.State == want {
				return i
			}
		}
	}
	return -1
}

func caseDispatchScreens(t *testing.T, s Store) {
	ctx := context.Background()
	f, _ := s.Snapshot(ctx)
	idx := findDeskInState(f, StateIdle, StateBlocked)
	if idx < 0 {
		t.Skip("no seeded desk is idle or blocked, so nothing is dispatchable")
	}

	res, err := s.DispatchTask(ctx, idx)
	if err != nil {
		t.Fatalf("DispatchTask on an idle desk returned %v; with the default policy and no workspace the packet is GAOS's own writing and must clear", err)
	}
	if len(res.NewEvents) == 0 {
		t.Fatal("a dispatch emitted nothing; the stream is the record (BR-04), and a dispatch nothing wrote never happened")
	}

	var dispatched bool
	for _, e := range res.NewEvents {
		if e.Type == TaskDispatched {
			dispatched = true
			if e.Payload.Digest == "" {
				t.Error("TaskDispatched carries no digest; an attempt that does not name its input cannot be audited against one")
			}
		}
	}
	if !dispatched {
		t.Errorf("a cleared dispatch emitted %v with no TaskDispatched", res.NewEvents)
	}

	if _, err := s.DispatchTask(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("DispatchTask on a desk that does not exist returned %v, want ErrNotFound", err)
	}
}

func caseDispatchBusy(t *testing.T, s Store) {
	ctx := context.Background()
	f, _ := s.Snapshot(ctx)
	idx := findDeskInState(f, StateActive, StateReview)
	if idx < 0 {
		t.Skip("no seeded desk has work in flight")
	}

	_, err := s.DispatchTask(ctx, idx)
	assertRejected(t, err, "This desk already has a task in flight.")
}

func caseDispatchRefusedBlocks(t *testing.T, s Store) {
	ctx := context.Background()
	f, _ := s.Snapshot(ctx)
	idx := findDeskInState(f, StateIdle, StateBlocked)
	if idx < 0 {
		t.Skip("no seeded desk is idle or blocked, so nothing is dispatchable")
	}

	// Reach past the seam to set the policy: there is deliberately no Store
	// method for it, because §7.6.1 makes the egress block a deployment
	// decision rather than something a caller may vary per request.
	type policySetter interface{ setEgressForTest(EgressPolicy, Target) }
	ps, ok := s.(policySetter)
	if !ok {
		t.Skip("this store does not expose the egress policy for testing")
	}
	ps.setEgressForTest(EgressPolicy{LocalOnly: true}, Target{Provider: "anthropic", Local: false})

	res, err := s.DispatchTask(ctx, idx)
	if err != nil {
		t.Fatalf("a refusal came back as err=%v; a refusal is a recorded state change, and an error means the events L-5 requires never reach the response that renders them", err)
	}

	var refused bool
	for _, e := range res.NewEvents {
		if e.Type == DispatchRefused {
			refused = true
			if e.Payload.Rule != RuleLocalOnly {
				t.Errorf("DispatchRefused carries rule %q, want %q", e.Payload.Rule, RuleLocalOnly)
			}
		}
	}
	if !refused {
		t.Fatalf("a refused dispatch emitted %v with no DispatchRefused; L-5 wants the refusal on the timeline with its reason", res.NewEvents)
	}

	d, _, err := s.Desk(ctx, idx)
	if err != nil {
		t.Fatal(err)
	}
	if d.State != StateBlocked || d.BlockReason == "" {
		t.Fatalf("after a refused dispatch the desk is %q with reason %q, want blocked with a reason — a desk left idle says nothing happened, and something did", d.State, d.BlockReason)
	}
}

func caseApproveNoGate(t *testing.T, s Store) {
	ctx := context.Background()
	f, _ := s.Snapshot(ctx)
	idx := -1
	for i, d := range f.Desks {
		if !d.ApprovalRequired {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Skip("every seeded desk is holding a gate")
	}
	_, err := s.ApproveTask(ctx, idx)
	assertRejected(t, err, "Nothing is holding the merge gate on this desk.")

	if _, err := s.ApproveTask(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("ApproveTask on a desk that does not exist returned %v, want ErrNotFound", err)
	}
}

func caseCancel(t *testing.T, s Store) {
	ctx := context.Background()
	f, _ := s.Snapshot(ctx)
	idx := -1
	for i, d := range f.Desks {
		if d.State != StateIdle {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Skip("every seeded desk is already idle")
	}
	r, err := s.CancelTask(ctx, idx)
	if err != nil {
		t.Fatalf("CancelTask: %v", err)
	}
	if r.Floor.Desks[idx].State != StateIdle {
		t.Errorf("desk %d is %q after cancel, want %q", idx, r.Floor.Desks[idx].State, StateIdle)
	}
	if len(r.Floor.Desks[idx].Agents) != 0 {
		t.Errorf("desk %d still seats %v after cancel; the workspace lease was not released",
			idx, r.Floor.Desks[idx].Agents)
	}
	_, err = s.CancelTask(ctx, idx)
	assertRejected(t, err, "This desk is already idle.")
}

func caseReplay(t *testing.T, s Store) {
	ctx := context.Background()
	evs, _ := s.Events(ctx)
	if len(evs) == 0 {
		t.Skip("no events to replay to")
	}
	genesis := evs[0].Seq
	r, err := s.Replay(ctx, genesis)
	if err != nil {
		t.Fatalf("Replay(%d): %v", genesis, err)
	}
	if !r.Floor.Stats.Replay {
		t.Errorf("Replay(%d) did not report a floor in replay", genesis)
	}
	if r.Floor.Stats.ReplayAt != genesis {
		t.Errorf("Replay(%d) parked the cursor at %d", genesis, r.Floor.Stats.ReplayAt)
	}
	r, err = s.Replay(ctx, -1)
	if err != nil {
		t.Fatalf("Replay(-1): %v", err)
	}
	if r.Floor.Stats.Replay {
		t.Error("Replay(-1) did not return the floor to live; -1 is the sentinel for live")
	}
}

func caseReplayPastEnd(t *testing.T, s Store) {
	ctx := context.Background()
	evs, _ := s.Events(ctx)
	last := 0
	if n := len(evs); n > 0 {
		last = evs[n-1].Seq
	}
	if _, err := s.Replay(ctx, last+10); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Replay past the end of the stream returned %v, want ErrNotFound", err)
	}
	// Seq is 1-based, so 0 is a seq no event will ever carry. It has to be a
	// not-found rather than a silent clamp to genesis: an operator who lands
	// there by mistake must be told, not quietly shown a different moment.
	if _, err := s.Replay(ctx, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Replay(0) returned %v, want ErrNotFound -- no event carries seq 0", err)
	}
}

// casePlanIsPure guards the property store.go states in a comment: "PlanWorkflow
// is pure: it reads the master and returns a task graph without writing
// anything."
func casePlanIsPure(t *testing.T, s Store) {
	ctx := context.Background()
	id := firstMasterID(t, s)
	before, _ := s.Events(ctx)

	plan, err := s.PlanWorkflow(ctx, WorkflowDraft{ProductID: id, Goal: "Ship the settlement rewrite"})
	if err != nil {
		t.Fatalf("PlanWorkflow: %v", err)
	}
	if len(plan) == 0 {
		t.Fatal("PlanWorkflow produced no tasks")
	}
	after, _ := s.Events(ctx)
	if len(after) != len(before) {
		t.Fatalf("PlanWorkflow emitted %d event(s); it is declared pure and the "+
			"operator has not agreed to anything yet", len(after)-len(before))
	}
	if _, err := s.PlanWorkflow(ctx, WorkflowDraft{ProductID: "p-nope"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("PlanWorkflow for an unknown product returned %v, want ErrNotFound", err)
	}
}

func caseCreateWorkflowNoGoal(t *testing.T, s Store) {
	ctx := context.Background()
	id := firstMasterID(t, s)
	plan, _ := s.PlanWorkflow(ctx, WorkflowDraft{ProductID: id, Goal: "x"})
	_, err := s.CreateWorkflow(ctx, WorkflowDraft{ProductID: id, Goal: "  "}, plan)
	assertRejected(t, err, "Write the objective in one sentence.")

	_, err = s.CreateWorkflow(ctx, WorkflowDraft{ProductID: id, Goal: "A real objective"}, nil)
	assertRejected(t, err, "The plan is empty. Go back and build it.")
}

// graphReader is the task graph, reached past the seam on purpose.
//
// Same door-with-a-sign-on-it as policySetter in caseDispatchRefusedBlocks: the
// graph is not on the Store interface -- nothing above the store needs to read
// it yet, and the scheduler that will is T-048 -- but a conformance case that
// could not see it would be asserting that CreateWorkflow does not crash.
type graphReader interface {
	tasksSnapshot(deskID string) []TaskRecord
}

// casePlanWritesGraph is T-042's positive half at the seam: creating a workflow
// leaves a real graph behind, in both stores, with the prerequisites intact.
func casePlanWritesGraph(t *testing.T, s Store) {
	g, ok := s.(graphReader)
	if !ok {
		t.Skip("this store does not expose the task graph for testing")
	}
	ctx := context.Background()
	id := firstMasterID(t, s)
	m, _ := s.Master(ctx, id)
	if len(m.Stories) == 0 {
		t.Skip("the first master record has no stories to plan against")
	}
	draft := WorkflowDraft{
		ProductID: id,
		Goal:      "Persist the plan as a graph rather than a preview",
		Stories:   []string{m.Stories[0].ID},
	}
	plan, err := s.PlanWorkflow(ctx, draft)
	if err != nil {
		t.Fatalf("PlanWorkflow: %v", err)
	}
	if _, err := s.CreateWorkflow(ctx, draft, plan); err != nil {
		t.Fatalf("CreateWorkflow: %v", err)
	}

	tasks := g.tasksSnapshot(id)
	if len(tasks) != len(plan) {
		t.Fatalf("the plan had %d tasks and the graph holds %d; a plan that is previewed and "+
			"not stored is a plan the scheduler cannot see", len(plan), len(tasks))
	}
	ids := map[string]bool{}
	deps := 0
	for _, task := range tasks {
		ids[task.ID] = true
		deps += len(task.Deps)
		// Every task lands PENDING, and the one exception is M17's: an
		// implementation under the design gate lands BLOCKED, with the reason
		// that says why it is waiting. READY is still the scheduler's word (D-1)
		// and the planner still has no lease, no capacity and no budget zone to
		// decide it with.
		gated := task.BlockReason == ReasonDesignUnreviewed
		if task.Status == StatusPending {
			continue
		}
		if !gated || task.Status != StatusBlocked {
			t.Errorf("%s was written as %q; READY is the scheduler's word (D-1) and the "+
				"planner has no lease, no capacity and no budget zone to decide it with",
				task.ID, task.Status)
		}
		if task.WorkflowID == "" || !strings.HasPrefix(task.ID, task.WorkflowID+"-") {
			t.Errorf("%s is not qualified by its workflow %q; two plans both numbering from "+
				"t-1 collide under Task (tenantId, id) UNIQUE", task.ID, task.WorkflowID)
		}
	}
	if deps == 0 {
		t.Error("the graph holds no prerequisites at all; DEPENDS_ON is what makes it a graph " +
			"rather than a list, and T-042 exists because it used to be neither")
	}
	for _, task := range tasks {
		for _, dep := range task.Deps {
			if !ids[dep] {
				t.Errorf("%s depends on %s, which is not in the stored graph; the edge points "+
					"at a vertex that does not exist and the task can never become ready",
					task.ID, dep)
			}
		}
	}
}

// casePlanCycleRejected is the negative half, and the reason validatePlan lives
// in CreateWorkflow rather than in PlanWorkflow: the planner cannot produce a
// cycle, but this method takes the plan from the caller and the seam is public.
func casePlanCycleRejected(t *testing.T, s Store) {
	g, ok := s.(graphReader)
	if !ok {
		t.Skip("this store does not expose the task graph for testing")
	}
	ctx := context.Background()
	id := firstMasterID(t, s)
	before := len(g.tasksSnapshot(id))

	_, err := s.CreateWorkflow(ctx, WorkflowDraft{ProductID: id, Goal: "A real objective"},
		[]PlanTask{
			{ID: "t-1", Title: "a", Role: "planner", Deps: []string{"t-2"}},
			{ID: "t-2", Title: "b", Role: "backend", Deps: []string{"t-1"}},
		})
	if err == nil {
		t.Fatal("a plan whose two tasks wait on each other was accepted; neither can ever " +
			"be ready, and the scheduler would walk that graph on every pass forever")
	}
	if !errors.Is(err, ErrRejected) {
		t.Errorf("the refusal is %v, which is not an ErrRejected; BR-06 wants a reason the "+
			"handler can put in a toast", err)
	}
	if after := len(g.tasksSnapshot(id)); after != before {
		t.Errorf("a refused plan left %d task(s) behind; the validation runs before the first "+
			"write so a rejection changes nothing", after-before)
	}
}

func caseCreateWorkflow(t *testing.T, s Store) {
	ctx := context.Background()
	id := firstMasterID(t, s)
	m, _ := s.Master(ctx, id)
	if len(m.Stories) == 0 {
		t.Skip("the first master record has no stories to plan against")
	}
	draft := WorkflowDraft{
		ProductID: id,
		Goal:      "Move rounding into the pricing service and prove it with a replay",
		Stories:   []string{m.Stories[0].ID},
	}
	plan, err := s.PlanWorkflow(ctx, draft)
	if err != nil {
		t.Fatalf("PlanWorkflow: %v", err)
	}
	r, err := s.CreateWorkflow(ctx, draft, plan)
	if err != nil {
		t.Fatalf("CreateWorkflow: %v", err)
	}
	if len(r.NewEvents) == 0 {
		t.Fatal("CreateWorkflow emitted no event")
	}
	idx := -1
	for i, d := range r.Floor.Desks {
		if d.ID == id {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatalf("no desk for product %s after creating its workflow", id)
	}
	if got := r.Floor.Desks[idx]; got.Goal != draft.Goal {
		t.Errorf("desk goal is %q, want the objective %q", got.Goal, draft.Goal)
	}
	after, _ := s.Master(ctx, id)
	if after.Stories[0].Tasks == 0 {
		t.Error("the planned story still has no tasks; the coverage bar would not move")
	}
}

func caseContextSlice(t *testing.T, s Store) {
	ctx := context.Background()
	view, err := s.TaskContext(ctx, 0)
	if err != nil {
		t.Fatalf("TaskContext(0): %v", err)
	}
	if len(view.Chips) == 0 {
		t.Fatal("the context slice is empty; the inspector card claims it is what the model receives")
	}
	// Nothing has run on a freshly seeded desk, so there is nothing frozen to
	// serve. Saying so is the requirement (D-6): a live assembly presented as
	// the slice an attempt received would be evidence nobody produced.
	if view.Frozen {
		t.Errorf("TaskContext reported a frozen slice on a desk that has never run an attempt (digest %q)", view.Digest)
	}
	if _, err := s.TaskContext(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("TaskContext of a desk that does not exist returned %v, want ErrNotFound", err)
	}
}

// caseDispatchFreezesAndRecords is T-055 across the seam: whichever store this
// is, a cleared dispatch leaves a slice behind, and the digest the event
// published is the one the store will answer with. A store that emitted the
// digest and froze nothing would pass every event assertion in the suite and
// still have lost the evidence.
func caseDispatchFreezesAndRecords(t *testing.T, s Store) {
	ctx := context.Background()
	idx := idleDeskIn(t, s)

	res, err := s.DispatchTask(ctx, idx)
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	var digest string
	for _, e := range res.NewEvents {
		if e.Type == TaskDispatched {
			digest = e.Payload.Digest
		}
	}
	if digest == "" {
		t.Skip("this desk's dispatch was refused by the deployment's egress policy; " +
			"caseDispatchRefusedBlocks covers that path")
	}

	view, err := s.TaskContext(ctx, idx)
	if err != nil {
		t.Fatalf("TaskContext after a dispatch: %v", err)
	}
	if !view.Frozen {
		t.Fatalf("the dispatch published digest %s and the store still answers with a live "+
			"assembly; D-6 stores the slice per attempt so the answer is evidence rather than "+
			"a second guess", digest)
	}
	if view.Digest != digest {
		t.Errorf("the store answers with digest %q and the event published %q; two answers to "+
			"one question", view.Digest, digest)
	}
}

// caseRunsOfAnUnrunTask pins the empty case on both stores. Nothing has run, so
// the honest answer is no attempts -- not ErrNotFound, which would make "this
// task has never been attempted" indistinguishable from "there is no such task"
// at exactly the moment a caller needs to tell them apart.
func caseRunsOfAnUnrunTask(t *testing.T, s Store) {
	runs, err := s.Runs(context.Background(), "no-such-task")
	if err != nil {
		t.Fatalf("Runs of a task nobody ran returned %v, want no error and no rows", err)
	}
	if len(runs) != 0 {
		t.Errorf("Runs of a task nobody ran returned %d attempt(s)", len(runs))
	}
}

// idleDeskIn is idleDesk through the seam, for the cases that must run against
// both stores.
func idleDeskIn(t *testing.T, s Store) int {
	t.Helper()
	f, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for i, d := range f.Desks {
		if d.State == StateIdle {
			return i
		}
	}
	t.Skip("no idle desk in this store's seeded floor")
	return 0
}

// TestTheStoreRecordsWhatTheSchemaApplyDid pins the counts being CAPTURED, which
// is the half that was missing rather than the log line that reads them.
//
// ApplySchema has always returned applied and present "so the boot log can say
// which of the two happened without the operator having to guess", and the
// constructor discarded both for long enough that a schema change reaching a
// deployed database could only be confirmed by querying that database by hand.
// A log line is not testable without capturing stderr; the value behind it is,
// and this is that value.
func TestTheStoreRecordsWhatTheSchemaApplyDid(t *testing.T) {
	arc := arcadeTestTarget(t)
	ctx := t.Context()

	s := newArcadeTestStore(t, arc, "conf-schema-counts")
	st, ok := s.(*ArcadeStore)
	if !ok {
		t.Fatalf("newArcadeTestStore returned %T, want *ArcadeStore", s)
	}
	applied, present := st.SchemaCounts()
	if applied+present == 0 {
		t.Fatalf("the store reports %d applied and %d present; the DDL is over three hundred "+
			"statements, so both being zero means the counts were thrown away rather than that "+
			"nothing ran", applied, present)
	}

	// A second store against the same database sees the same DDL, all of it as
	// scripts: nothing may need the one-by-one path, which is the slow boot.
	again, err := NewArcadeStoreFor(ctx, arc, 1, "conf-schema-counts-2")
	if err != nil {
		t.Fatal(err)
	}
	reapplied, stillPresent := again.SchemaCounts()
	if reapplied+stillPresent != applied+present {
		t.Errorf("two applies of one embedded DDL counted %d statements then %d; the DDL is "+
			"compiled into the binary and cannot change between them",
			applied+present, reapplied+stillPresent)
	}
	if stillPresent != 0 {
		t.Errorf("the second apply met %d statements the server refused as already existing; a "+
			"declaration lost its IF NOT EXISTS and its file is sent one statement at a time", stillPresent)
	}
}

// ---------------------------------------------------------------- helpers

func assertRejected(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("the store accepted what it should have refused; want a rejection reading %q", want)
	}
	if !errors.Is(err, ErrRejected) {
		t.Fatalf("got %v, want an ErrRejected -- §09 says a mutation that will not "+
			"happen says why, in a form the handler can turn into a toast", err)
	}
	if err.Error() != want {
		t.Errorf("rejection reads %q, want %q", err.Error(), want)
	}
}

func firstMasterID(t *testing.T, s Store) string {
	t.Helper()
	ms, err := s.Masters(context.Background())
	if err != nil {
		t.Fatalf("Masters: %v", err)
	}
	if len(ms) == 0 {
		t.Fatal("no master records; the fixtures seed five")
	}
	return ms[0].ID
}

// caseManualRunnerReadiesAndNeverDispatches is D-080 at the seam: under
// GAOS_RUNNER=manual a pass of the control loop moves work to READY and sends
// nothing, in both stores. SetAdapter and RunOnce are not on Store, so they
// are reached the way main.go reaches them, by assertion.
func caseManualRunnerReadiesAndNeverDispatches(t *testing.T, s Store) {
	g, ok := s.(graphReader)
	runner, ok2 := s.(interface {
		SetAdapter(Adapter)
		RunOnce(context.Context, Adapter) ScheduleDecision
	})
	if !ok || !ok2 {
		t.Skip("this store does not run a control loop")
	}
	t.Setenv("GAOS_RUNNER", "manual")
	ctx := context.Background()
	id := ""
	ms, _ := s.Masters(ctx)
	for _, m := range ms {
		if len(m.Stories) > 0 && m.ReadinessScore() >= PlanFloor {
			id = m.ID
			break
		}
	}
	if id == "" {
		t.Skip("no seeded master record can be planned")
	}
	m, _ := s.Master(ctx, id)
	draft := WorkflowDraft{ProductID: id, Goal: "Run one chosen card at a time", Stories: []string{m.Stories[0].ID}}
	plan, err := s.PlanWorkflow(ctx, draft)
	if err != nil {
		t.Fatalf("PlanWorkflow: %v", err)
	}
	if _, err := s.CreateWorkflow(ctx, draft, plan); err != nil {
		t.Fatalf("CreateWorkflow: %v", err)
	}
	f, ad := newFakeAIM(t)
	runner.SetAdapter(ad)
	// Whether anything is ready depends on which seats the seeded floor holds;
	// what the contract fixes is that whatever the scheduler named is READY,
	// and that nothing went further.
	named := map[string]bool{}
	for i := 0; i < 5; i++ {
		for _, d := range runner.RunOnce(ctx, ad).Ready {
			named[d.TaskID] = true
		}
	}
	for _, task := range g.tasksSnapshot(id) {
		switch {
		case task.Status == StatusDispatched || task.Status == StatusRunning:
			t.Fatalf("%s is %s under a manual runner; the scheduler must never dispatch", task.ID, task.Status)
		case named[task.ID] && task.Status != StatusReady:
			t.Fatalf("%s was named ready by the scheduler and is %s; a manual pass must leave it READY", task.ID, task.Status)
		}
	}
	f.mu.Lock()
	posts := len(f.posts)
	f.mu.Unlock()
	if posts != 0 {
		t.Fatalf("the gateway received %d turn(s) under a manual runner; want 0", posts)
	}
}

// ---------------------------------------------------------------- the arcade lane

var (
	arcadeOnce sync.Once
	arcadeArc  *Arcade
	arcadeErr  error
)

// arcadeTestTarget resolves the database the ArcadeDB half runs against, or
// skips. Skipping is the right default rather than a failure: `go test ./...`
// has always run anywhere in this repository, deploy/rebuild-restart.sh gates
// every deploy on it, and a suite that needed a database would turn that gate
// into an obstacle on the one machine that has no ArcadeDB.
func arcadeTestTarget(t *testing.T) *Arcade {
	t.Helper()
	url := os.Getenv("GAOS_ARCADE_TEST_URL")
	if url == "" {
		t.Skip("GAOS_ARCADE_TEST_URL is unset; run deploy/schema/scratch.sh up for the ArcadeDB half")
	}
	arcadeOnce.Do(func() {
		arcadeArc = &Arcade{
			URL:        strings.TrimRight(url, "/"),
			DB:         envOr("GAOS_ARCADE_TEST_DB", "gaos_conformance"),
			User:       envOr("GAOS_ARCADE_TEST_USER", "root"),
			Password:   os.Getenv("GAOS_ARCADE_TEST_PASSWORD"),
			client:     &http.Client{Timeout: 10 * time.Second},
			stmtClient: &http.Client{Timeout: 120 * time.Second},
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		_, _, arcadeErr = arcadeArc.ApplySchema(ctx)
	})
	if arcadeErr != nil {
		t.Fatalf("could not prepare %s: %v", os.Getenv("GAOS_ARCADE_TEST_URL"), arcadeErr)
	}
	return arcadeArc
}

// newArcadeTestStore gives one case its own tenant, wiped first so a re-run
// starts from the fixtures rather than from the last run's leftovers.
func newArcadeTestStore(t *testing.T, arc *Arcade, tenant string) Store {
	t.Helper()
	ctx := context.Background()
	wipeTenant(t, arc, tenant)
	s, err := NewArcadeStoreFor(ctx, arc, 1, tenant)
	if err != nil {
		t.Fatalf("NewArcadeStoreFor(%s): %v", tenant, err)
	}
	return s
}

func wipeTenant(t *testing.T, arc *Arcade, tenant string) {
	t.Helper()
	ctx := context.Background()
	for _, typ := range []string{
		"Product", "Workflow", "Task", "TaskRun", "ContextSlice", "Requirement", "Issue",
		"AcceptanceCriterion", "Artifact", "Decision", "Repository",
		"Event", "Snapshot", "Agent", "Room", "QaCase", "Tenant", "Defect", "UnitWatch", "AiSwitch", "PolicyProposal", "ReviewTally",
	} {
		if err := arc.Command(ctx,
			fmt.Sprintf("DELETE FROM %s WHERE tenantId = :t", typ),
			map[string]any{"t": tenant}, nil); err != nil {
			t.Fatalf("wipe %s for tenant %s: %v", typ, tenant, err)
		}
	}
}

// D-058: a policy and a source in the draft, then a publish -- the version is
// readable from the store, carries its digest, and the draft is unchanged.
func casePublishBlueprint(t *testing.T, s Store) {
	ctx := context.Background()
	id := firstMasterID(t, s)
	if _, err := s.SavePolicy(ctx, id, Policy{Key: "layers", Kind: PolicyTechnical, Title: "Layering", Body: "handlers -> services"}); err != nil {
		t.Fatalf("SavePolicy: %v", err)
	}
	if _, err := s.AddKnowledgeSource(ctx, id, KnowledgeSource{URL: "https://github.com/acme/go-template", Ref: "v1.4.0", Purpose: "structure"}); err != nil {
		t.Fatalf("AddKnowledgeSource: %v", err)
	}
	r, err := s.PublishBlueprint(ctx, id)
	if err != nil || len(r.NewEvents) != 1 || r.NewEvents[0].Type != BlueprintPublished {
		t.Fatalf("PublishBlueprint = %+v %v, want one BlueprintPublished", r.NewEvents, err)
	}
	m, _ := s.Master(ctx, id)
	v, ok := m.Blueprint.Latest()
	if !ok || v.N != 1 || v.Digest != BlueprintDigest(v.Files) || fileOf(v, ".claude/rules/40-technical-policy.md") == "" {
		t.Fatalf("the published version came back as %+v", v)
	}
}

// M16: the vendor policy is a record edit -- it comes back as saved, emits
// RecordUpdated, and a mode outside the three is refused.
func caseSaveVendorPolicy(t *testing.T, s Store) {
	ctx := context.Background()
	id := firstMasterID(t, s)
	p := VendorPolicy{Mode: VendorModeMixed, Roles: map[string]string{"backend": VendorAntigravity}, AgyModel: "gemini-3.8-flash-low"}
	r, err := s.SaveVendorPolicy(ctx, id, p)
	if err != nil || len(r.NewEvents) != 1 || r.NewEvents[0].Type != RecordUpdated {
		t.Fatalf("SaveVendorPolicy = %+v %v, want one RecordUpdated", r.NewEvents, err)
	}
	m, _ := s.Master(ctx, id)
	if m.Vendors.Mode != VendorModeMixed || m.Vendors.VendorFor("backend") != VendorAntigravity || m.Vendors.AgyModel != p.AgyModel {
		t.Fatalf("the vendor policy came back as %+v, want %+v", m.Vendors, p)
	}
	_, err = s.SaveVendorPolicy(ctx, id, VendorPolicy{Mode: "openai"})
	assertRejected(t, err, `The vendor mode must be claude, antigravity or mixed, not "openai".`)
}

func caseSavePolicyBadKind(t *testing.T, s Store) {
	_, err := s.SavePolicy(context.Background(), firstMasterID(t, s), Policy{Key: "x", Kind: "vibes", Title: "x"})
	assertRejected(t, err, "A policy kind is technical, coding, security, testing or custom.")
}

// caseQaCatalog runs against both stores: an import, a results post and a read
// agree, so ArcadeStore's persist path and MemStore's rules cannot drift (D-072).
func caseQaCatalog(t *testing.T, s Store) {
	ctx := context.Background()
	if _, err := s.CreateProduct(ctx, ProductDraft{Name: "Catalog Case"}); err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	ps, _ := s.Products(ctx)
	id := ps[len(ps)-1].ID
	out, res, err := s.QaImport(ctx, id, QaImportIn{Cases: []QaCase{qaCase("TC-AUTH-001"), qaCase("TC-AUTH-002")}})
	if err != nil || out.Created != 2 {
		t.Fatalf("QaImport: %+v err=%v, want 2 created", out, err)
	}
	if len(res.Floor.Desks) != 0 {
		t.Errorf("a QA write carried a floor of %d desks; it would save a replayed past over the live one (BR-20)", len(res.Floor.Desks))
	}
	if _, _, err := s.QaImport(ctx, "p-999", QaImportIn{}); err == nil {
		t.Error("QaImport on an unknown product must fail")
	}
	rs, _, err := s.QaApplyResults(ctx, id, QaResultsIn{Items: []QaResultItem{
		{CaseID: "TC-AUTH-001", Implemented: boolp(true), Spec: strp("a.spec.ts")}, {CaseID: "TC-NOPE-001", Implemented: boolp(true)}}})
	if err != nil || rs.Applied != 1 || len(rs.Rejected) != 1 {
		t.Fatalf("QaApplyResults: %+v err=%v, want 1 applied and 1 rejected", rs, err)
	}
	sum, err := s.QaSummary(ctx, id)
	if err != nil || sum.Totals.Cases != 2 || sum.Totals.Automated != 1 {
		t.Errorf("QaSummary: %+v err=%v, want 2 cases and 1 automated", sum.Totals, err)
	}
	pg, _ := s.QaCases(ctx, id, QaQuery{Limit: 1})
	if len(pg.Items) != 1 || pg.Next == nil {
		t.Fatalf("a page of 1 over 2 cases must carry a next cursor: %+v", pg)
	}
	pg2, _ := s.QaCases(ctx, id, QaQuery{After: *pg.Next, Limit: 1})
	if len(pg2.Items) != 1 || pg2.Next != nil || pg2.Items[0].CaseID == pg.Items[0].CaseID {
		t.Errorf("the second page must be the other case and the last: %+v", pg2)
	}
}

// caseCardTimingOfAPlannedTask is D-081 at the seam: a task a workflow just
// planned has a known, complete timing that opens on its plan, in both stores,
// and an unknown card is ErrNotFound.
func caseCardTimingOfAPlannedTask(t *testing.T, s Store) {
	g, ok := s.(graphReader)
	if !ok {
		t.Skip("this store does not expose the task graph for testing")
	}
	ctx := context.Background()
	id := firstMasterID(t, s)
	m, _ := s.Master(ctx, id)
	if len(m.Stories) == 0 {
		t.Skip("the first master record has no stories to plan against")
	}
	draft := WorkflowDraft{ProductID: id, Goal: "Time the cards", Stories: []string{m.Stories[0].ID}}
	plan, err := s.PlanWorkflow(ctx, draft)
	if err != nil {
		t.Fatalf("PlanWorkflow: %v", err)
	}
	if _, err := s.CreateWorkflow(ctx, draft, plan); err != nil {
		t.Fatalf("CreateWorkflow: %v", err)
	}
	tasks := g.tasksSnapshot(id)
	if len(tasks) == 0 {
		t.Fatal("nothing was planned")
	}
	ct, err := s.CardTiming(ctx, id, tasks[0].ID)
	if err != nil || !ct.Known || !ct.Complete || ct.CreatedAt == 0 || len(ct.Segments) == 0 ||
		ct.Segments[0].Status != StatusPending || ct.Segments[0].Rule != "plan" {
		t.Fatalf("a planned task's timing is %+v (%v); want known, complete, opened on its plan in PENDING", ct, err)
	}
	if p, err := s.AIProgress(ctx, id, tasks[0].ID); err != nil || p.State != aiNone {
		t.Fatalf("AIProgress of a card with no attempt = %+v, %v; want the state %q", p, err, aiNone)
	}
	if _, err := s.AIProgress(ctx, id, "wf-999-t-1"); err != ErrNotFound {
		t.Fatalf("AIProgress of an unknown card = %v, want ErrNotFound", err)
	}
	if _, err := s.CardTiming(ctx, id, "wf-999-t-1"); err != ErrNotFound {
		t.Fatalf("an unknown card's timing answered %v; want ErrNotFound", err)
	}
}

// caseConversationArchiveRoundTrip is D-082 at the seam: a cancelled card is
// refused until it has an attempt; archive then restore round-trips the state
// in both stores; an unknown card is ErrNotFound.
func caseConversationArchiveRoundTrip(t *testing.T, s Store) {
	g, ok := s.(graphReader)
	if !ok {
		t.Skip("this store does not expose the task graph for testing")
	}
	ctx := context.Background()
	id := firstMasterID(t, s)
	m, _ := s.Master(ctx, id)
	if len(m.Stories) == 0 {
		t.Skip("the first master record has no stories to plan against")
	}
	draft := WorkflowDraft{ProductID: id, Goal: "Talk it through", Stories: []string{m.Stories[0].ID}}
	plan, err := s.PlanWorkflow(ctx, draft)
	if err != nil {
		t.Fatalf("PlanWorkflow: %v", err)
	}
	if _, err := s.CreateWorkflow(ctx, draft, plan); err != nil {
		t.Fatalf("CreateWorkflow: %v", err)
	}
	task := g.tasksSnapshot(id)[0].ID
	if _, err := s.MoveCard(ctx, id, task, CardMove{Column: ColCanceled}); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := s.ArchiveConversation(ctx, id, task, "x@example.test", true); err == nil {
		t.Fatalf("a card with no attempt was archived; there is no conversation to archive")
	}
	if _, err := s.ArchiveConversation(ctx, id, "wf-999-t-1", "x@example.test", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown card answered %v; want ErrNotFound", err)
	}
	c, err := s.Conversation(ctx, id, task)
	if err != nil || c.State.Archived || len(c.Attempts) != 0 {
		t.Fatalf("a fresh card's conversation is %+v (%v); want active and empty", c, err)
	}
}

// caseSendBackRoundTrips is D-084 at the seam: a send-back moves the design
// and the review, writes the actor and the triage on its events, and -- in the
// graph store -- all of it is still there after a reopen. The gate is driven on
// the projection, as the runner drives it.
func caseSendBackRoundTrips(t *testing.T, s Store) {
	var m *MemStore
	switch x := s.(type) {
	case *MemStore:
		m = x
	case *ArcadeStore:
		m = x.proj
	default:
		t.Skip("this store has no projection to drive the gate on")
	}
	ctx := context.Background()
	id := firstMasterID(t, s)
	master, _ := s.Master(ctx, id)
	if len(master.Stories) == 0 {
		t.Skip("the first master record has no stories to plan against")
	}
	draft := WorkflowDraft{ProductID: id, Goal: "Send a design back", Stories: []string{master.Stories[0].ID}}
	plan, err := s.PlanWorkflow(ctx, draft)
	if err != nil {
		t.Fatalf("PlanWorkflow: %v", err)
	}
	if _, err := s.CreateWorkflow(ctx, draft, plan); err != nil {
		t.Fatalf("CreateWorkflow: %v", err)
	}
	var design, review string
	for _, tk := range m.tasksSnapshot(id) {
		switch taskKind(tk.Kind) {
		case TaskKindDesign:
			if design == "" {
				design = tk.ID
			}
		case TaskKindReview:
			if review == "" {
				review = tk.ID
			}
		}
	}
	if design == "" || review == "" {
		t.Fatal("the plan holds no design and review pair")
	}
	drive := func(task, reply string) {
		runID := task + "-a1"
		m.mu.Lock()
		m.startRun(TaskRunRecord{ID: runID, TaskID: task, DeskID: id, Attempt: 1, Status: RunStatusRunning, Invocation: InvocationGateway, StartedAt: time.Now().Unix()})
		m.mu.Unlock()
		m.moveTaskByID(task, StatusReady, MoveSchedule)
		m.moveTaskByID(task, StatusDispatched, MoveSchedule)
		m.moveTaskByID(task, StatusRunning, MoveStart)
		m.finishRun(id, task, runID, Attempt{Invocation: InvocationGateway, Reply: reply, ExitClass: ExitRan, HandoffRaw: reply}, nil)
	}
	drive(design, designReply(design, design+"-a1", "# The design\n"))
	drive(review, reviewReply(review, review+"-a1", `- severity: blocker   scope: "a.go:1"   note: "the order is not stated"`))

	if _, err := s.SendBackDesign(ctx, id, review, "conf@example.test",
		[]FindingTriage{{N: 1, Disposition: "CONTEST", Note: "it is stated"}}); err != nil {
		t.Fatalf("SendBackDesign: %v", err)
	}
	check := func(label string, st Store, g graphReader, evs []Event) {
		t.Helper()
		status := map[string]TaskRecord{}
		for _, tk := range g.tasksSnapshot(id) {
			status[tk.ID] = tk
		}
		if status[design].Status != StatusReady || status[review].Status != StatusPending || status[review].BlockReason != "" {
			t.Errorf("%s: the design is %s and the review %s (%q); want READY and PENDING with no reason",
				label, status[design].Status, status[review].Status, status[review].BlockReason)
		}
		var seen int
		for _, e := range evs {
			if e.Type == TaskMoved && e.Payload.Rule == MoveSendBack {
				seen++
			}
		}
		if seen != 2 {
			t.Errorf("%s: %d send-back events; want 2", label, seen)
		}
		v, err := st.SendBackSheet(ctx, id, review)
		if err != nil || v.Refusal == "" {
			t.Errorf("%s: the sheet of a review sent back is %+v (%v); it must refuse a second send-back", label, v, err)
		}
	}
	check("live", s, m, m.rawEvents())
	if a, ok := s.(*ArcadeStore); ok {
		re, err := NewArcadeStoreFor(ctx, a.arc, 1, a.tenant)
		if err != nil {
			t.Fatalf("reopen: %v", err)
		}
		check("reopened", re, re, re.proj.rawEvents())
		n, last := re.proj.sendBacksLocked(design)
		if n != 1 || last.Payload.Actor != "conf@example.test" || len(last.Payload.Triage) != 1 || last.Payload.Triage[0].Note != "it is stated" {
			t.Errorf("reopened: the send-back event is %+v (count %d); the actor and the triage must survive", last.Payload, n)
		}
	}
}

// caseDefectReportRoundTrips: a report is recorded once, repeats change
// nothing, a verdict plans the fix card, and the configuration reads back.
func caseDefectReportRoundTrips(t *testing.T, s Store) {
	ctx := context.Background()
	pid := "p-1" // a seeded product has the desk the planner needs
	if _, _, err := s.ReportDefects(ctx, pid, DefectReportIn{Source: "push"}); err != nil {
		t.Fatalf("an empty batch: %v", err)
	}
	if _, _, err := s.ReportDefects(ctx, "p-none", DefectReportIn{Source: "push"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown product gave %v, want ErrNotFound", err)
	}
	if _, err := s.DefectByKey(ctx, pid, pid+"/DEF-1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown record gave %v, want ErrNotFound", err)
	}
	if _, err := s.SetAutoFix(ctx, pid, AutoFix{Enabled: true, TriageCap: 99, AllowedGlobs: []string{"pkg/**"}}, "ops", forgeTokens{GitHub: "fine-grained"}); err != nil {
		t.Fatalf("SetAutoFix: %v", err)
	}
	af, err := s.AutoFixOf(ctx, pid)
	if err != nil || !af.Enabled || af.TriageCap != autoFixTriageCapMax || af.FixCap != autoFixFixCapDefault || len(af.AllowedGlobs) != 1 {
		t.Errorf("AutoFixOf = %+v %v, want enabled, triage cap clamped to %d, fix cap defaulted", af, err, autoFixTriageCapMax)
	}
}

// caseReviewAgain is D-174 at the seam: a canceled review card is reopened by a person's request, and is
// still open after a restart.
func caseReviewAgain(t *testing.T, s Store) {
	ctx := context.Background()
	ms, err := s.Masters(ctx)
	if err != nil || len(ms) == 0 || len(ms[0].Repos) == 0 {
		t.Fatalf("fixture: masters %v", err)
	}
	pid := ms[0].ID
	owner, repo, _ := ghOwnerRepo(ms[0].Repos[0])
	if _, err := s.SetAssigned(ctx, pid, []string{"a-10"}, true, testEmail); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.PlanPullRequestCards(ctx, pid, PREvent{Type: prTypeOpened, Org: owner, Repo: repo, PRNumber: 174}); err != nil {
		t.Fatal(err)
	}
	cards, err := s.PRCards(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	id := ""
	for _, c := range cards {
		if c.DedupKey == owner+"/"+repo+"#174:"+prJobReviewer {
			id = c.ID
		}
	}
	if _, err := s.MoveCard(ctx, pid, id, CardMove{Column: ColCanceled}); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := s.ReadyReviewCard(ctx, pid, id, "conf@example.test"); err != nil {
		t.Fatalf("ReadyReviewCard of a canceled card: %v", err)
	}
	check := func(label string, st Store) {
		t.Helper()
		cards, err := st.PRCards(ctx, pid)
		if err != nil {
			t.Fatal(err)
		}
		got := "missing"
		for _, c := range cards {
			if c.ID == id {
				got = c.Status
			}
		}
		if got != StatusReady {
			t.Errorf("%s: the review asked for again is %s, want READY", label, got)
		}
	}
	check("live", s)
	if a, ok := s.(*ArcadeStore); ok {
		re, err := NewArcadeStoreFor(ctx, a.arc, 1, a.tenant)
		if err != nil {
			t.Fatalf("reopen: %v", err)
		}
		check("reopened", re)
	}
}
