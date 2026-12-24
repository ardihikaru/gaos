package main

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// The analytics rows (D-163, docs/designs/analytics.md §3).

const tallyNow = int64(1_800_000_000)

// tallyStore is a MemStore whose failures a test sets.
type tallyStore struct {
	*MemStore
	waiting int
	convErr map[string]error // by card
	saveErr error
	saves   []int  // the size of each save
	pull    string // the one pull request a repository card opened
	read    []string
}

func (s *tallyStore) Waiting() (int, time.Time, int) { return s.waiting, time.Time{}, 0 }

func (s *tallyStore) Conversation(ctx context.Context, productID, taskID string) (Conversation, error) {
	s.read = append(s.read, taskID)
	if err := s.convErr[taskID]; err != nil {
		return Conversation{}, err
	}
	return s.MemStore.Conversation(ctx, productID, taskID)
}

func (s *tallyStore) SaveReviewTallies(ctx context.Context, rows []ReviewTally) (Result, error) {
	s.saves = append(s.saves, len(rows))
	if s.saveErr != nil {
		return Result{}, s.saveErr
	}
	return s.MemStore.SaveReviewTallies(ctx, rows)
}

func (s *tallyStore) repositoryCardOfPull(_, ref string) (repositoryCard, bool) {
	return repositoryCard{}, ref == s.pull
}

// authorAnswers is a forge that answers by pull request number.
type authorAnswers struct {
	login map[int]string
	err   map[int]error
	asked []int
}

func (a *authorAnswers) pullRequest(_ context.Context, _, _ string, n int) (ghPR, error) {
	a.asked = append(a.asked, n)
	return authoredBy(a.login[n]), a.err[n]
}

type tallyEnv struct {
	*tallyPasser
	st    *tallyStore
	forge *authorAnswers
	logs  []string
}

func newTallyEnv(t *testing.T) *tallyEnv {
	t.Helper()
	was := autoFixNow
	autoFixNow = func() int64 { return tallyNow }
	t.Cleanup(func() { autoFixNow = was })
	e := &tallyEnv{st: &tallyStore{MemStore: NewMemStore(1), convErr: map[string]error{}},
		forge: &authorAnswers{login: map[int]string{}, err: map[int]error{}}}
	e.tallyPasser = newTallyPasser(e.st, func(f string, a ...any) { e.logs = append(e.logs, fmt.Sprintf(f, a...)) })
	e.pause, e.rd = 0, e.forge
	return e
}

// catalogPrompt is a prompt whose catalog has the given policies.
func catalogPrompt(ids ...string) string {
	return codingPolicyHeading + "\n\n## " + strings.Join(ids, "\n## ") + "\n"
}

type tallyTurn struct{ prompt, reply string }

// card stores the posted review of acme/api#n, whose last run ended at the given time.
func (e *tallyEnv) card(n int, end int64, turns ...tallyTurn) string {
	e.st.mu.Lock()
	defer e.st.mu.Unlock()
	id := fmt.Sprintf("wf-900-t-%d", n)
	e.st.tasks = append(e.st.tasks, TaskRecord{ID: id, WorkflowID: "wf-900", DeskID: "p-1", Role: "pr-reviewer", Status: StatusDone,
		BlockReason: reasonReviewPosted, DedupKey: fmt.Sprintf("acme/api#%d:%s", n, prJobReviewer)})
	for i, turn := range turns {
		run := runIDFor(id, i+1)
		e.st.runs = append(e.st.runs, TaskRunRecord{ID: run, TaskID: id, DeskID: "p-1", Attempt: i + 1, Status: RunStatusExited,
			EndedAt: end - int64(len(turns)-1-i)*60})
		e.st.recordHandoff(ArtifactRecord{ID: run + "-" + ArtifactPrompt, Kind: ArtifactPrompt, TaskID: id, RunID: run, Body: turn.prompt})
		e.st.recordHandoff(ArtifactRecord{ID: run + "-" + ArtifactReply, Kind: ArtifactReply, TaskID: id, RunID: run, Body: turn.reply})
	}
	return id
}

// broken is a turn that reported one breach of GO-101.
func broken() tallyTurn {
	return tallyTurn{catalogPrompt("GO-101"), prReplyOf("medium", "1. svc/a.go:5 [GO-101] — bad (medium).")}
}

func (e *tallyEnv) save(t *testing.T, rows ...ReviewTally) {
	t.Helper()
	if _, err := e.st.MemStore.SaveReviewTallies(t.Context(), rows); err != nil {
		t.Fatal(err)
	}
}

func (e *tallyEnv) row(t *testing.T, id string) *ReviewTally {
	t.Helper()
	return tallyRow(t, e.st, id)
}

func tallyRow(t *testing.T, st Store, id string) *ReviewTally {
	t.Helper()
	rows, err := st.ReviewTallies(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i := range rows {
		if rows[i].ID == id {
			return &rows[i]
		}
	}
	return nil
}

func TestWhatAReviewCounts(t *testing.T) {
	known := map[string]string{"GO-101": "medium", "GO-102": "low", "GO-1": "low"}
	long := strings.Repeat("d/", 200) + "a.go"
	for name, tc := range map[string]struct {
		severity, body string
		want           []TallyFinding
	}{
		"a policy of the catalog":     {"medium", "1. svc/a.go:5 [GO-101] — bad (medium).", []TallyFinding{{"GO-101", "svc/a.go"}}},
		"an unknown one before it":    {"medium", "1. svc/a.go:5 [GO-999] [GO-101] — bad (medium).", []TallyFinding{{"GO-101", "svc/a.go"}}},
		"only an unknown one":         {"medium", "1. svc/a.go:5 [GO-999] — bad (medium).", nil},
		"an id that is no code":       {"medium", "1. svc/a.go:5 [GO-1] — bad (medium).", nil},
		"no policy at all":            {"high", "1. svc/a.go:5 [GENERAL] — a race (high).\n2. svc/a.go:6 [PP-3] — a gap (high).", nil},
		"what a clean review checked": {"none", "1. svc/a.go:5 [GO-101] — fine.\n2. svc/b.go:5 [GO-102] — fine (none).", nil},
		"a finding of a clean review": {"none", "1. svc/a.go:5 [GO-101] — bad (low).", []TallyFinding{{"GO-101", "svc/a.go"}}},
		"a code in the path":          {"medium", "1. svc/[GO-101]/a.go:5 — bad (medium).", nil},
		"a code in a fence":           {"medium", "1. svc/a.go:5 — bad (medium).\n   ```go\n   // [GO-101]\n   ```", nil},
		"no path":                     {"medium", "1. [GO-101] — bad (medium).", []TallyFinding{{"GO-101", ""}}},
		"a long path":                 {"medium", "1. " + long + ":5 [GO-101] — bad (medium).", []TallyFinding{{"GO-101", long[:tallyPathMax]}}},
		"two findings": {"medium", "1. svc/a.go:5 [GO-101] — bad (medium).\n2. svc/b.go:7 [GO-102] — bad (low).",
			[]TallyFinding{{"GO-101", "svc/a.go"}, {"GO-102", "svc/b.go"}}},
	} {
		if got := tallyFindings(tc.severity, tc.body, known); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: the review counts %+v, want %+v", name, got, tc.want)
		}
	}
	if got := tallyFindings("low", strings.Repeat("1. a.go:1 [GO-101] — x (low).\n", tallyFindingMax+5), known); len(got) != tallyFindingMax {
		t.Errorf("a review of %d findings keeps %d, want %d", tallyFindingMax+5, len(got), tallyFindingMax)
	}
}

func TestAPostedReviewIsSavedAsData(t *testing.T) {
	const goodCode = "1. svc/a.go:5 [GO-101] — bad (medium).\n   Reason: r.\n   Reference: https://docs.example.test/p#go-101\n   ```go\n   x()\n   ```"
	setup := func(t *testing.T) *gapEnv {
		e := newGapEnv(t)
		e.rd.pr = authoredBy("dev-one")
		e.rv.cache.put(e.card.DedupKey, prContext{HeadSHA: rvHead, PolicyRequired: true, PolicyDocsBase: "https://docs.example.test",
			PolicyKind: policyKindBE, PolicyIDs: map[string]string{"GO-101": "medium"}})
		return e
	}
	e := setup(t)
	e.st.runs = append(e.st.runs, TaskRunRecord{ID: runIDFor(e.card.ID, 1), TaskID: e.card.ID, DeskID: "p-1", Attempt: 1, EndedAt: 1060})
	e.run("critical", goodCode+"\n"+gapFinding)
	owner, repo, n, _ := prKeyParts(e.card.DedupKey)
	want := ReviewTally{ID: e.card.ID, ProductID: "p-1", Repo: owner + "/" + repo, Number: n, Round: 1, Author: "dev-one",
		Catalog: true, At: 1060, Findings: []TallyFinding{{"GO-101", "svc/a.go"}}}
	if got := tallyRow(t, e.st, e.card.ID); got == nil || !reflect.DeepEqual(*got, want) {
		t.Errorf("the posted review is stored as %+v, want %+v", got, want)
	}

	e = setup(t) // the forge does not say who opened it, but GAOS read it before
	e.rd.prErr = errors.New("down")
	if _, err := e.st.UpsertPullRequest(t.Context(), PullRequest{ProductID: "p-1", Repo: owner + "/" + repo, Number: n, Kind: PRKindReview, Author: "dev-two"}); err != nil {
		t.Fatal(err)
	}
	e.run("medium", goodCode)
	if got := tallyRow(t, e.st, e.card.ID); got == nil || got.Author != "dev-two" {
		t.Errorf("without an answer of the forge the row is %+v, want the stored author dev-two", got)
	}

	e = setup(t) // no catalog: nothing can be counted
	e.rv.cache.put(e.card.DedupKey, prContext{HeadSHA: rvHead})
	e.run("medium", goodCode)
	if got := tallyRow(t, e.st, e.card.ID); got == nil || got.Catalog || len(got.Findings) != 0 {
		t.Errorf("a review without a catalog is stored as %+v, want a row without catalog and findings", got)
	}

	e = setup(t) // nothing reached the pull request
	e.fp.err = &ghError{Status: 500}
	e.run("medium", goodCode)
	if got := tallyRow(t, e.st, e.card.ID); got != nil {
		t.Errorf("a review that was not posted has a row: %+v", got)
	}
}

func TestAFailedSaveDoesNotStopTheReview(t *testing.T) {
	e := newGapEnv(t)
	e.rv.st = &tallyStore{MemStore: e.st, saveErr: errors.New("refused")}
	var logs []string
	e.rv.logf = func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }
	c := e.run("medium", goodFinding)
	if len(e.fp.posted) != 1 || c.Status != StatusDone || !reviewPosted(c.BlockReason) {
		t.Errorf("a failed save stopped the review: posted %d, card %s %q", len(e.fp.posted), c.Status, c.BlockReason)
	}
	if !strings.Contains(strings.Join(logs, "\n"), "the analytics row of "+e.card.ID+" could not be saved") {
		t.Errorf("the failed save is not in the log: %q", logs)
	}
}

func TestThePassReadsPostedReviewsWithoutARow(t *testing.T) {
	e := newTallyEnv(t)
	old := e.card(1, tallyNow-200, broken())
	last := e.card(2, tallyNow-100, broken(),
		tallyTurn{catalogPrompt("GO-102"), prReplyOf("medium", "1. svc/b.go:5 [GO-102] — bad (medium).\n2. svc/b.go:9 [GO-103] — bad (medium).")})
	noPrompt := e.card(3, tallyNow-300, tallyTurn{"", broken().reply})
	noReply := e.card(4, tallyNow-400, tallyTurn{catalogPrompt("GO-101"), "nothing to see"})
	noCatalog := e.card(5, tallyNow-500, tallyTurn{"just the diff, GO-101", broken().reply})
	unposted := e.card(6, tallyNow-600, broken())
	e.st.taskByIDLocked(unposted).BlockReason = reasonReviewStale
	done := e.card(7, tallyNow-700, broken())
	e.save(t, ReviewTally{ID: done, ProductID: "p-1", Repo: "acme/api", Number: 7, At: tallyNow - 700, Author: "dev-one"})

	if _, _, err := e.list(t.Context()); err != nil || e.Missing() != 5 {
		t.Fatalf("before the pass %d reviews are missing (%v), want 5", e.Missing(), err)
	}
	e.tallyPass(t.Context())
	if want := []string{last, old, noPrompt, noReply, noCatalog}; !slices.Equal(e.st.read, want) {
		t.Fatalf("the pass read %v, want the posted cards without a row, the newest first: %v", e.st.read, want)
	}
	if got := e.row(t, last); got == nil || !reflect.DeepEqual(got.Findings, []TallyFinding{{"GO-102", "svc/b.go"}}) || !got.Catalog || got.At != tallyNow-100 {
		t.Errorf("the row is %+v, want only the last attempt's finding that its catalog had", got)
	}
	for _, id := range []string{noPrompt, noReply} {
		if got := e.row(t, id); got == nil || !got.Unread || got.Catalog || len(got.Findings) != 0 {
			t.Errorf("the review %s without its texts is stored as %+v, want it unread", id, got)
		}
	}
	if got := e.row(t, noCatalog); got == nil || got.Unread || got.Catalog || len(got.Findings) != 0 {
		t.Errorf("a review without a catalog is stored as %+v, want it read and without findings", got)
	}
	if e.row(t, unposted) != nil {
		t.Error("a review that was not posted has a row")
	}
	if e.Missing() != 0 || (*tallyPasser)(nil).Missing() != 0 {
		t.Errorf("after the pass %d reviews are missing, want 0", e.Missing())
	}

	for n := 11; n <= 22; n++ {
		e.card(n, tallyNow-int64(n), broken())
	}
	e.st.saves = nil
	if e.tallyPass(t.Context()); !slices.Equal(e.st.saves, []int{tallyBatch, 2}) {
		t.Errorf("12 rows were saved as %v, want %d at a time", e.st.saves, tallyBatch)
	}
}

func TestThePassEndsWhenWritesWaitOrGAOSStops(t *testing.T) {
	e := newTallyEnv(t)
	id := e.card(1, tallyNow, broken())
	e.st.waiting = 1
	e.tallyPass(t.Context())
	if len(e.st.read) != 0 || len(e.st.saves) != 0 || e.Missing() != 1 {
		t.Errorf("with a waiting write the pass read %v and saved %v, missing %d; want nothing done and 1 missing", e.st.read, e.st.saves, e.Missing())
	}
	e.st.waiting = 0
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if e.tallyPass(stopped); len(e.st.read) != 0 {
		t.Errorf("the pass read %v after the shutdown", e.st.read)
	}
	if e.tallyPass(t.Context()); e.row(t, id) == nil || e.Missing() != 0 {
		t.Errorf("the next pass left the review out, %d missing", e.Missing())
	}
}

func TestAFailingReviewIsGivenUp(t *testing.T) {
	e := newTallyEnv(t)
	good := e.card(1, tallyNow-100, broken())
	bad := e.card(2, tallyNow, broken())
	e.st.convErr[bad] = errors.New("no answer")
	for i := 1; i <= tallyStrikes; i++ {
		if e.tallyPass(t.Context()); len(e.st.read) != i || e.row(t, good) != nil {
			t.Fatalf("pass %d read %v, want it to end at the database error", i, e.st.read)
		}
	}
	e.tallyPass(t.Context())
	if len(e.st.read) != tallyStrikes+1 || e.st.read[tallyStrikes] != good || e.row(t, good) == nil {
		t.Errorf("after %d failures the pass read %v, want it to leave %s and go on with %s", tallyStrikes, e.st.read, bad, good)
	}
	if e.Missing() != 1 {
		t.Errorf("%d reviews are missing, want 1: a review that was given up is still not counted", e.Missing())
	}
}

func TestWhoOpenedAnOldPullRequest(t *testing.T) {
	e := newTallyEnv(t)
	for n := 1; n <= 5; n++ {
		e.card(n, tallyNow-int64(n), broken())
	}
	if _, err := e.st.UpsertPullRequest(t.Context(), PullRequest{ProductID: "p-1", Repo: "acme/api", Number: 1, Kind: PRKindReview}); err == nil {
		t.Fatal("the fixture's product must not follow acme/api") // so the stored author is put in by hand
	}
	key := pullRequestKey("p-1", "acme/api", 1)
	e.st.pullRequests[key] = PullRequest{Key: key, ProductID: "p-1", Repo: "acme/api", Number: 1, Author: "dev-one"}
	e.forge.err[2] = &ghError{Status: 404}
	e.forge.err[3] = errors.New("no answer")
	e.forge.err[4] = &ghError{Status: 403, Limited: true}
	e.forge.login[5] = "dev-five"
	check := func(when string, asked []int, authors ...string) {
		t.Helper()
		if !slices.Equal(e.forge.asked, asked) {
			t.Errorf("%s: the forge was asked for %v, want %v", when, e.forge.asked, asked)
		}
		for i, want := range authors {
			r := e.row(t, fmt.Sprintf("wf-900-t-%d", i+1))
			if r == nil || r.Author != want || r.NoAuthor != (i == 1) {
				t.Errorf("%s: the row of #%d is %+v, want the author %q", when, i+1, r, want)
			}
		}
	}
	e.tallyPass(t.Context())
	check("first pass, a rate limit ends the reads", []int{2, 3, 4}, "dev-one", "", "", "", "")

	e.forge.asked, e.forge.err = nil, map[int]error{}
	e.forge.login[2], e.forge.login[3], e.forge.login[4] = "dev-late", "dev-three", "dev-four"
	e.tallyPass(t.Context())
	check("second pass, a 404 is final", []int{3, 4, 5}, "dev-one", "", "dev-three", "dev-four", "dev-five")

	e.forge.asked = nil
	e.tallyPass(t.Context())
	check("third pass, nothing is left", nil, "dev-one", "", "dev-three", "dev-four", "dev-five")
}

func TestTheForgeReadsAreLimited(t *testing.T) {
	e := newTallyEnv(t)
	if e.readsMax != 100 {
		t.Errorf("a pass may ask the forge %d times, want 100", e.readsMax)
	}
	e.readsMax = 2
	for n := 1; n <= 4; n++ {
		e.card(n, tallyNow-int64(n), broken())
		e.forge.login[n] = "dev-one"
	}
	e.tallyPass(t.Context())
	if !slices.Equal(e.forge.asked, []int{1, 2}) {
		t.Errorf("with a limit of 2 a pass asked the forge for %v, want [1 2]", e.forge.asked)
	}
	e.tallyPass(t.Context())
	if !slices.Equal(e.forge.asked, []int{1, 2, 3, 4}) {
		t.Errorf("after the next pass the forge was asked for %v, want [1 2 3 4]", e.forge.asked)
	}
	if e.Missing() != 0 {
		t.Errorf("the limit kept %d reviews without a row", e.Missing())
	}
}

func TestTheAuthorIsForgottenAfterTwoYears(t *testing.T) {
	e := newTallyEnv(t)
	limit := time.Unix(tallyNow, 0).AddDate(0, -24, 0).Unix()
	found := []TallyFinding{{"GO-101", "svc/a.go"}}
	e.save(t, ReviewTally{ID: "old", Repo: "acme/api", Number: 1, Author: "dev-one", At: limit - 1, Findings: found},
		ReviewTally{ID: "young", Repo: "acme/api", Number: 2, Author: "dev-one", At: limit, Findings: found})
	late := e.card(3, limit-1, broken())
	e.forge.login[3] = "dev-one"
	e.tallyPass(t.Context())
	for _, id := range []string{"old", late} {
		if r := e.row(t, id); r == nil || r.Author != "" || !r.NoAuthor || !reflect.DeepEqual(r.Findings, found) {
			t.Errorf("24 months after the review the row %s is %+v, want no author and the same findings", id, r)
		}
	}
	if r := e.row(t, "young"); r.Author != "dev-one" || r.NoAuthor {
		t.Errorf("a row younger than 24 months lost its author: %+v", r)
	}
	if len(e.forge.asked) != 0 {
		t.Errorf("the forge was asked for an author that must not be kept: %v", e.forge.asked)
	}
}

func TestWhatGAOSOrABotOpened(t *testing.T) {
	st := &tallyStore{MemStore: NewMemStore(1), pull: "acme/api#4"}
	st.fixPRs["f-1"] = FixPR{ID: "f-1", ProductID: "p-1", DefectKey: "p-1/case-1", Repo: "Acme/API", Number: 1, Branch: "gaos/fix-1"}
	st.fixPRs["f-2"] = FixPR{ID: "f-2", ProductID: "p-1", DefectKey: "p-1/" + revisionPrefix + "x", Repo: "acme/api", Number: 2, Branch: "gaos/fix-2"}
	// A branch that looks like GAOS's own, with no record of GAOS behind it.
	key := pullRequestKey("p-1", "acme/api", 3)
	st.pullRequests[key] = PullRequest{Key: key, ProductID: "p-1", Repo: "acme/api", Number: 3, Author: "dev-one", HeadRef: "gaos/fix-3"}
	for _, tc := range []struct {
		name, author string
		number       int
		want         bool
	}{
		{"a fix pull request of GAOS", "dev-one", 1, true},
		{"a pull request GAOS only revised", "dev-one", 2, false},
		{"a branch name alone", "dev-one", 3, false},
		{"a repository card's pull request", "dev-one", 4, true},
		{"a bot", "helper[bot]", 5, true},
		{"a person", "dev-one", 6, false},
	} {
		if got := openedByGAOS(t.Context(), st, ReviewTally{ProductID: "p-1", Repo: "acme/api", Number: tc.number, Author: tc.author}); got != tc.want {
			t.Errorf("%s: opened by GAOS or a bot is %v, want %v", tc.name, got, tc.want)
		}
	}
}

// caseReviewTallies holds for every store: a save replaces by id, a read is a copy, and a restart reads more
// than one page back.
func caseReviewTallies(t *testing.T, s Store) {
	ctx := context.Background()
	rows := make([]ReviewTally, tallyPage+3)
	for i := range rows {
		rows[i] = ReviewTally{ID: fmt.Sprintf("t-%04d", i), ProductID: "p-1", Repo: "acme/api", Number: i + 1, Round: 1 << 30, At: tallyNow}
	}
	if _, err := s.SaveReviewTallies(ctx, rows); err != nil {
		t.Fatal(err)
	}
	full := ReviewTally{ID: "t-0001", ProductID: "p-1", Repo: "acme/api", Number: 2, Round: 2, Author: "dev-one", NoAuthor: true, Auto: true,
		Catalog: true, Unread: true, At: tallyNow + 1, Findings: []TallyFinding{{"GO-101", "svc/a.go"}, {"FE-201", ""}}}
	in := full.Clone()
	res, err := s.SaveReviewTallies(ctx, []ReviewTally{in})
	if err != nil || len(res.ReviewTallies) != 1 || len(res.NewEvents) != 0 {
		t.Fatalf("a save answers %+v, %v; want its one row and no event", res, err)
	}
	in.Findings[0].Code = "changed"
	before, err := s.ReviewTallies(ctx)
	if err != nil || len(before) != len(rows) || !reflect.DeepEqual(before[1], full) {
		t.Fatalf("%d rows (%v), want %d with the replaced one as %+v", len(before), err, len(rows), full)
	}
	before[1].Findings[0].Code = "changed"
	if again, _ := s.ReviewTallies(ctx); !reflect.DeepEqual(again[1], full) {
		t.Errorf("changing a read row changed the store: %+v", again[1])
	}
	if a, ok := s.(*ArcadeStore); ok {
		reopened, err := NewArcadeStoreFor(ctx, a.arc, 1, a.tenant)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := s.ReviewTallies(ctx)
		if after, _ := reopened.ReviewTallies(ctx); !reflect.DeepEqual(after, want) {
			t.Errorf("after a restart %d rows differ from the %d saved", len(after), len(want))
		}
	}
}

// A repository the token may not read is skipped for the pass; it must not hold up the others.
func TestAForbiddenRepositoryDoesNotHoldUpTheOthers(t *testing.T) {
	e := newTallyEnv(t)
	for n := 1; n <= 3; n++ {
		e.card(n, tallyNow-int64(n), broken())
	}
	e.st.tasks[len(e.st.tasks)-1].DedupKey = "acme/web#3:" + prJobReviewer
	e.forge.err[1] = &ghError{Status: 403}
	e.forge.login[2], e.forge.login[3] = "dev-two", "dev-three"
	e.tallyPass(t.Context())
	if !slices.Equal(e.forge.asked, []int{1, 3}) {
		t.Errorf("after a 403 for acme/api#1 the forge was asked for %v, want [1 3]: only that repository is skipped", e.forge.asked)
	}

	// An expired token of one forge ends the reads of that forge only.
	withGitLabHost(t, "gitlab.example.test")
	e = newTallyEnv(t)
	for n := 1; n <= 3; n++ {
		e.card(n, tallyNow-int64(n), broken())
	}
	for i := range e.st.tasks {
		if k := e.st.tasks[i].DedupKey; k == "acme/api#1:"+prJobReviewer || k == "acme/api#2:"+prJobReviewer {
			e.st.tasks[i].DedupKey = "gitlab.example.test/" + k
		}
	}
	e.forge.err[1] = &ghError{Status: 401}
	e.forge.login[2], e.forge.login[3] = "gitlab:dev-two", "dev-three"
	e.tallyPass(t.Context())
	if !slices.Equal(e.forge.asked, []int{1, 3}) {
		t.Errorf("after a 401 of GitLab the forges were asked for %v, want [1 3]: GitHub has its own token", e.forge.asked)
	}
}

// A review whose run has no time is in no period, and must not claim its violations before every other review.
func TestAReviewWithoutATimeIsNotCounted(t *testing.T) {
	e := newTallyEnv(t)
	id := e.card(1, 0, broken())
	e.tallyPass(t.Context())
	if r := e.row(t, id); r == nil || !r.Unread || len(r.Findings) != 0 {
		t.Errorf("the review without a time is stored as %+v, want it unread and without findings", r)
	}
}
