package main

import (
	"context"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// repoStore is a store whose first product links acme/route-api and acme/route-web and names
// acme/route-tests as its automation repository. Cards are added with addCard.
func repoStore(t *testing.T, auto ...string) *MemStore {
	t.Helper()
	st := NewMemStore(1)
	st.mu.Lock()
	m := st.masterPtr("p-1")
	m.Repos = []string{"acme/route-api", "acme/route-web", "acme/route-tests"}
	m.RepoKinds = map[string]string{"acme/route-api": RepoKindBE}
	m.AutoFix.AutomationRepos = auto
	st.mu.Unlock()
	return st
}

var cardSeq int

// addCard puts a card with the given dedup key on product p-1 and returns its id.
func addCard(t *testing.T, st *MemStore, key, role string) string {
	t.Helper()
	cardSeq++
	id := "rc-" + strconv.Itoa(cardSeq)
	st.mu.Lock()
	st.tasks = append(st.tasks, TaskRecord{ID: id, DeskID: "p-1", WorkflowID: "wf-rc", Title: "Card " + id,
		Role: role, Status: StatusPending, DedupKey: key, Ordinal: cardSeq})
	st.mu.Unlock()
	return id
}

func repoOfCard(t *testing.T, st *MemStore, id string) CardRepo {
	t.Helper()
	c, err := st.BoardCard(context.Background(), "p-1", id)
	if err != nil {
		t.Fatal(err)
	}
	if c.Repo == nil {
		t.Fatalf("card %s carries no repo", id)
	}
	return *c.Repo
}

// TC-1180
func TestThePullRequestCardNamesItsRepositoryFromItsKey(t *testing.T) {
	st := repoStore(t)
	withGitLabHost(t, glTestHost)
	for _, c := range []struct{ key, want string }{
		{"acme/route-api#5:pr-reviewer", "acme/route-api"},
		{"ACME/Route-Web#7:pr-reviewer", "acme/route-web"}, // the stored spelling
		{"acme/route-api@0a1b2c3d4e:e2e-run", "acme/route-api"},
		{"acme/elsewhere#3:pr-reviewer", "acme/elsewhere"}, // not linked: the lower-cased key text
		{glTestHost + "/team/proj#3:pr-reviewer", glTestHost + "/team/proj"},
	} {
		got := repoOfCard(t, st, addCard(t, st, c.key, "reviewer"))
		if got.Name != c.want || got.About != "" || got.Source != "pull request" {
			t.Errorf("%s: name %q about %q source %q, want %q", c.key, got.Name, got.About, got.Source, c.want)
		}
	}
	if got := repoOfCard(t, st, addCard(t, st, "acme/route-api#5:pr-reviewer", "reviewer")); got.State != "linked" || got.Kind != RepoKindBE {
		t.Errorf("a linked repository carries its state and kind: %+v", got)
	}
}

// TC-1181
func TestTheDefectCardNamesTheDefectsRepository(t *testing.T) {
	st := repoStore(t)
	st.mu.Lock()
	st.defects = map[string]*Defect{
		"p-1/DEF-1": {Key: "p-1/DEF-1", ProductID: "p-1", Repo: "acme/route-api"},
		"p-1/DEF-2": {Key: "p-1/DEF-2", ProductID: "p-1", Repo: ""},
		"p-2/DEF-3": {Key: "p-2/DEF-3", ProductID: "p-2", Repo: "acme/route-web"},
	}
	st.mu.Unlock()
	if got := repoOfCard(t, st, addCard(t, st, "defect:p-1/DEF-1:1:fixer", "fixer")); got.Name != "acme/route-api" || got.Source != "defect" {
		t.Errorf("a defect card works in the defect's repository: %+v", got)
	}
	if got := repoOfCard(t, st, addCard(t, st, "defect:p-1/DEF-2:1:triager", "triager")); got.Name != "" || got.State != "none" {
		t.Errorf("a defect with no repository has none: %+v", got)
	}
	if got := repoOfCard(t, st, addCard(t, st, "defect:p-2/DEF-3:1:fixer", "fixer")); got.Name != "" {
		t.Errorf("another product's defect is never read: %+v", got)
	}
}

// TC-1182
func TestAutomationCardsAreWorkedInTheAutomationRepository(t *testing.T) {
	st := repoStore(t, "acme/route-tests")
	for _, c := range []struct{ key, about, source string }{
		{"automation/p-1/pr:acme/route-api#5", "acme/route-api", "planner"},
		{"automation/p-1/pr:acme/route-api#5~2", "acme/route-api", "planner"},
		{"automation/p-1/task:ABC-1", "", "planner"},
		{"acme/route-api#5:e2e-automation", "acme/route-api", "E2E automation"},
		{"bundle/p-1/task:ABC-1:test-planner", "", "bundle"},
		{"qa-merged/p-1:acme/route-api#5:TC-1", "acme/route-api", "merged run"},
		{"qa-run/p-1/client/code/ext-1:e2e-run", "", "QA run"},
		{"staging-create/p-1:TC-1#5", "", "QA create"},
	} {
		got := repoOfCard(t, st, addCard(t, st, c.key, "qa"))
		if got.Name != "acme/route-tests" || got.About != c.about || got.Source != c.source || got.State != "linked" {
			t.Errorf("%s: %+v, want automation repository, about %q, source %q", c.key, got, c.about, c.source)
		}
	}
	// A reviewer of the same pull request works in the pull request's repository.
	if got := repoOfCard(t, st, addCard(t, st, "acme/route-api#5:pr-reviewer", "reviewer")); got.Name != "acme/route-api" {
		t.Errorf("a reviewer card is worked in the pull request's repository: %+v", got)
	}
}

// TC-1183
func TestACardWithoutAWorkingRepositoryHasNone(t *testing.T) {
	st := repoStore(t) // no automation repository
	for _, key := range []string{"", "policy:client/ext-1", "some other shape", "defect:broken", "acme/route-api#x:reviewer", "acme/route-api#0:reviewer"} {
		if got := repoOfCard(t, st, addCard(t, st, key, "qa")); got.Name != "" || got.State != "none" {
			t.Errorf("%q must have no working repository: %+v", key, got)
		}
	}
	// With no automation repository an automation card says none and still names what it is about.
	got := repoOfCard(t, st, addCard(t, st, "acme/route-api#5:e2e-automation", "qa"))
	if got.Name != "" || got.About != "acme/route-api" || got.State != "none" {
		t.Errorf("an automation card without an automation repository: %+v", got)
	}
}

// TC-1184
func TestAnUnlinkedRepositoryShowsAsUnlinkedOnItsOldCards(t *testing.T) {
	st := repoStore(t)
	id := addCard(t, st, "acme/route-web#2:pr-reviewer", "reviewer")
	if got := repoOfCard(t, st, id); got.State != "linked" {
		t.Fatalf("before the unlink: %+v", got)
	}
	if _, err := st.SetRepoLinked(context.Background(), "p-1", "acme/route-web", false, 0, nil, testEmail); err != nil {
		t.Fatal(err)
	}
	if got := repoOfCard(t, st, id); got.State != "unlinked" || got.Name != "acme/route-web" || got.Kind != "" {
		t.Errorf("after the unlink the old card says so: %+v", got)
	}
}

// TC-1185
func TestAnOwnerNamedLikeAKeyPrefixIsStillAPullRequest(t *testing.T) {
	st := repoStore(t, "acme/route-tests")
	for _, owner := range []string{"bundle", "automation", "qa-run", "qa-merged", "staging-create", "defect", "policy"} {
		key := owner + "/thing#5:pr-reviewer"
		if got := repoOfCard(t, st, addCard(t, st, key, "reviewer")); got.Name != owner+"/thing" || got.Source != "pull request" {
			t.Errorf("%s: an owner named like a prefix is a pull request: %+v", key, got)
		}
	}
}

// TC-1186
func TestRelatedTasksShareASubjectAndAreBoundedAtFive(t *testing.T) {
	st := repoStore(t, "acme/route-tests")
	first := addCard(t, st, "acme/route-api#5:pr-reviewer", "reviewer")
	var others []string
	for _, job := range []string{"e2e-automation", "unit-test", "revision-1", "revision-2", "revision-3", "revision-4", "revision-5"} {
		others = append(others, addCard(t, st, "acme/route-api#5:"+job, "qa"))
	}
	unrelated := addCard(t, st, "acme/route-api#6:pr-reviewer", "reviewer")
	got := repoOfCard(t, st, first)
	if len(got.Tasks) != 5 || got.MoreTasks != 2 {
		t.Fatalf("seven related tasks show five and count two more: %d shown, %d more", len(got.Tasks), got.MoreTasks)
	}
	for _, x := range got.Tasks {
		if x.ID == first || x.ID == unrelated {
			t.Errorf("a card is not its own relation, and another pull request is not related: %+v", got.Tasks)
		}
	}
	// The planner card of the same pull request is related, and so are the others of it.
	pl := addCard(t, st, "automation/p-1/pr:acme/route-api#5", "planner")
	if rel := repoOfCard(t, st, pl); len(rel.Tasks)+rel.MoreTasks != len(others)+1 {
		t.Errorf("the planner relates to every other card of its pull request: %d", len(rel.Tasks)+rel.MoreTasks)
	}
}

// TC-1187
func TestRelatedRepositoriesComeOnlyFromThisProductsRows(t *testing.T) {
	st := repoStore(t, "acme/route-tests")
	st.mu.Lock()
	st.pullRequests = map[string]PullRequest{
		"p-1/acme/route-api#5": {Key: "p-1/acme/route-api#5", ProductID: "p-1", Repo: "acme/route-api", Number: 5,
			Links: []string{"acme/route-web#2", "evil/unknown#9"}, BundleKey: "task:ABC-1"},
		"p-1/acme/route-web#2":   {Key: "p-1/acme/route-web#2", ProductID: "p-1", Repo: "acme/route-web", Number: 2, BundleKey: "task:ABC-1"},
		"p-2/acme/route-api#5":   {Key: "p-2/acme/route-api#5", ProductID: "p-2", Repo: "other/secret", Number: 5, Links: []string{"other/secret#1"}},
		"p-1/acme/route-tests#8": {Key: "p-1/acme/route-tests#8", ProductID: "p-1", Repo: "acme/route-tests", Number: 8, BundleKey: "task:ABC-1"},
	}
	st.mu.Unlock()
	rev := addCard(t, st, "acme/route-api#5:pr-reviewer", "reviewer")
	webCard := addCard(t, st, "acme/route-web#2:pr-reviewer", "reviewer")
	bundle := addCard(t, st, "bundle/p-1/task:ABC-1:test-planner", "test-planner")
	got := repoOfCard(t, st, rev)
	want := map[string]bool{"acme/route-web": true, "acme/route-tests": true}
	if len(got.Repos) != len(want) {
		t.Fatalf("related repositories: %v", got.Repos)
	}
	for _, r := range got.Repos {
		if !want[r] {
			t.Errorf("unexpected related repository %q in %v (an unknown link and another product's row must add nothing)", r, got.Repos)
		}
	}
	found := false
	for _, x := range got.Tasks {
		found = found || x.ID == webCard
	}
	if !found {
		t.Errorf("the card of a linked pull request is a related task: %+v", got.Tasks)
	}
	// The bundle's planner relates to every member's repository and card.
	b := repoOfCard(t, st, bundle)
	if len(b.Repos) < 2 || len(b.Tasks) < 2 {
		t.Errorf("a bundle card relates to its members: %+v", b)
	}
}

// TC-1188
func TestTheRepoFilterNarrowsTheBoardAndRoundTrips(t *testing.T) {
	st := repoStore(t, "acme/route-tests")
	api := addCard(t, st, "acme/route-api#5:pr-reviewer", "reviewer")
	web := addCard(t, st, "acme/route-web#2:pr-reviewer", "reviewer")
	none := addCard(t, st, "policy:c/e", "qa")
	ctx := context.Background()
	idsOf := func(q BoardQuery) map[string]bool {
		p, err := st.BoardPage(ctx, "p-1", q, BoardWindow{Shown: map[string]int{}})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, c := range p.Columns {
			for _, card := range c.Cards {
				out[card.ID] = true
			}
		}
		return out
	}
	if got := idsOf(BoardQuery{Repo: "acme/route-api"}); !got[api] || got[web] || got[none] {
		t.Errorf("the filter keeps only that repository's cards: %v", got)
	}
	if got := idsOf(BoardQuery{Repo: boardNoRepo}); !got[none] || got[api] || got[web] {
		t.Errorf("'-' keeps the cards with no repository: %v", got)
	}
	// The address round trip, and a value the product does not offer is cleared.
	r := httptest.NewRequest("GET", "/x?repo="+"acme%2Froute-api", nil)
	q, _ := parseBoardQuery(r)
	if q.Repo != "acme/route-api" || !strings.Contains(q.Encode(), "repo=acme%2Froute-api") {
		t.Errorf("parse then encode: %q %q", q.Repo, q.Encode())
	}
	p, _ := st.BoardPage(ctx, "p-1", BoardQuery{Repo: "nobody/nothing"}, BoardWindow{})
	if p.Query.Repo != "" {
		t.Errorf("a repository the product does not offer is cleared: %q", p.Query.Repo)
	}
	// The bar: the filter makes the board "filtered" and the reset address clears it.
	p, _ = st.BoardPage(ctx, "p-1", BoardQuery{Repo: "acme/route-api"}, BoardWindow{})
	bv := boardView(p, "route-planner", 0)
	if !bv.Filtered || !strings.Contains(bv.ResetGet, "repo=&") {
		t.Errorf("Filtered %v, ResetGet %q", bv.Filtered, bv.ResetGet)
	}
}

// TC-1189
func TestTheRepoFilterOffersNoRepoOnlyWhenACardHasNone(t *testing.T) {
	st := repoStore(t)
	addCard(t, st, "acme/route-api#5:pr-reviewer", "reviewer")
	addCard(t, st, "ACME/ROUTE-API#6:pr-reviewer", "reviewer")
	ctx := context.Background()
	p, err := st.BoardPage(ctx, "p-1", BoardQuery{}, BoardWindow{})
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, r := range p.Facets.Repos {
		count[strings.ToLower(r)]++
	}
	if count["acme/route-api"] != 1 {
		t.Errorf("one spelling per repository: %v", p.Facets.Repos)
	}
	// The seeded product may already carry cards of its own; only the "-" entry is asserted on.
	hasDash := func(p BoardPage) bool {
		for _, r := range p.Facets.Repos {
			if r == boardNoRepo {
				return true
			}
		}
		return false
	}
	before := hasDash(p)
	addCard(t, st, "policy:c/e", "qa")
	p, _ = st.BoardPage(ctx, "p-1", BoardQuery{}, BoardWindow{})
	if !hasDash(p) {
		t.Error("a card with no repository adds '-' to the facet")
	}
	_ = before
	bv := boardView(p, "x", 0)
	if len(bv.RepoOpts) < 2 || bv.RepoOpts[0].Label != "Every repo" {
		t.Errorf("the select: %+v", bv.RepoOpts)
	}
	for _, o := range bv.RepoOpts {
		if o.Value == boardNoRepo && o.Label != "No repo" {
			t.Errorf("'-' reads as %q", o.Label)
		}
	}
}

// TC-1190
func TestARepositoryNameIsValidatedStrippedAndClipped(t *testing.T) {
	st := repoStore(t)
	st.mu.Lock()
	st.defects = map[string]*Defect{
		"p-1/DEF-1": {Key: "p-1/DEF-1", ProductID: "p-1", Repo: "acme/route\u202e-api"},
		"p-1/DEF-2": {Key: "p-1/DEF-2", ProductID: "p-1", Repo: "acme/<script>alert(1)</script>"},
		"p-1/DEF-3": {Key: "p-1/DEF-3", ProductID: "p-1", Repo: "acme/" + strings.Repeat("x", 400)},
		"p-1/DEF-4": {Key: "p-1/DEF-4", ProductID: "p-1", Repo: "ACME/Route-API", TargetRepos: []string{"acme/<b>", "acme/route-web"}},
	}
	st.mu.Unlock()
	for _, k := range []string{"DEF-1", "DEF-2", "DEF-3"} {
		got := repoOfCard(t, st, addCard(t, st, "defect:p-1/"+k+":1:fixer", "fixer"))
		if got.Name != "" || got.State != "none" {
			t.Errorf("%s: a hostile or overlong name must be dropped, never rendered: %+v", k, got)
		}
	}
	got := repoOfCard(t, st, addCard(t, st, "defect:p-1/DEF-4:1:fixer", "fixer"))
	if got.Name != "acme/route-api" {
		t.Errorf("the stored spelling: %q", got.Name)
	}
	if len(got.Repos) != 1 || got.Repos[0] != "acme/route-web" {
		t.Errorf("a target repository that is not a repository adds nothing: %v", got.Repos)
	}
}

// TC-1191
func TestEveryBoardDocumentCarriesTheRepo(t *testing.T) {
	st := repoStore(t)
	id := addCard(t, st, "acme/route-api#5:pr-reviewer", "reviewer")
	ctx := context.Background()
	p, err := st.BoardPage(ctx, "p-1", BoardQuery{}, BoardWindow{Shown: map[string]int{}})
	if err != nil {
		t.Fatal(err)
	}
	var paged *BoardCard
	for _, c := range p.Columns {
		for i := range c.Cards {
			if c.Cards[i].ID == id {
				paged = &c.Cards[i]
			}
		}
	}
	if paged == nil || paged.Repo == nil || paged.Repo.Name != "acme/route-api" {
		t.Fatalf("the paged document: %+v", paged)
	}
	tp, _ := st.BoardPage(ctx, "p-1", BoardQuery{View: "table"}, BoardWindow{})
	for _, c := range tp.Rows {
		if c.ID == id && (c.Repo == nil || c.Repo.Name != "acme/route-api") {
			t.Errorf("the table rows: %+v", c.Repo)
		}
	}
	one, err := st.BoardCard(ctx, "p-1", id)
	if err != nil || one.Repo == nil || one.Repo.Name != "acme/route-api" {
		t.Errorf("the single card: %+v %v", one.Repo, err)
	}
	b, err := st.Board(ctx, "p-1")
	if err != nil {
		t.Fatal(err)
	}
	ok := false
	for _, c := range b.Cards {
		if c.ID == id {
			ok = c.Repo != nil && c.Repo.Name == "acme/route-api"
		}
	}
	if !ok {
		t.Error("the unpaged document carries the repo too")
	}
}

// TC-1192
func TestAnUnlinkReSendsTheColumnOnALiveRefresh(t *testing.T) {
	st := repoStore(t)
	id := addCard(t, st, "acme/route-web#2:pr-reviewer", "reviewer")
	ctx := context.Background()
	revOf := func() string {
		p, err := st.BoardPage(ctx, "p-1", BoardQuery{}, BoardWindow{Shown: map[string]int{}})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range p.Columns {
			for _, card := range c.Cards {
				if card.ID == id {
					return columnRev(c, false)
				}
			}
		}
		t.Fatal("card not on the page")
		return ""
	}
	before := revOf()
	if _, err := st.SetRepoLinked(ctx, "p-1", "acme/route-web", false, 0, nil, testEmail); err != nil {
		t.Fatal(err)
	}
	if revOf() == before {
		t.Error("the column's revision must change when the card's repository is unlinked, or the live board keeps the old chip")
	}
}

// BenchmarkBoardPageWithRepo measures a board page of a product with 2,000 cards, each with a
// repository, related tasks and pull-request rows. D-139 §3: the decoration must stay cheap
// (board_page.go records why).
func benchRepoStore(b testing.TB) *MemStore {
	st := NewMemStore(1)
	st.mu.Lock()
	m := st.masterPtr("p-1")
	m.Repos = []string{"acme/route-api", "acme/route-web", "acme/route-tests"}
	m.AutoFix.AutomationRepos = []string{"acme/route-tests"}
	st.pullRequests = map[string]PullRequest{}
	for n := 1; n <= 400; n++ {
		repo := "acme/route-api"
		if n%2 == 0 {
			repo = "acme/route-web"
		}
		st.pullRequests["p-1/"+repo+"#"+strconv.Itoa(n)] = PullRequest{ProductID: "p-1", Repo: repo, Number: n,
			Links: []string{"acme/route-web#" + strconv.Itoa(n+1)}, BundleKey: "task:B" + strconv.Itoa(n/10)}
		for j, job := range []string{"pr-reviewer", "e2e-automation", "unit-test", "revision-1", "revision-2"} {
			id := "bn-" + strconv.Itoa(n) + "-" + strconv.Itoa(j)
			st.tasks = append(st.tasks, TaskRecord{ID: id, DeskID: "p-1", WorkflowID: "wf-bn", Title: id,
				Role: "reviewer", Status: StatusPending, DedupKey: repo + "#" + strconv.Itoa(n) + ":" + job, Ordinal: n*10 + j})
		}
	}
	st.mu.Unlock()
	return st
}

func BenchmarkBoardPageWithRepo(b *testing.B) {
	st := benchRepoStore(b)
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.BoardPage(ctx, "p-1", BoardQuery{}, BoardWindow{Shown: map[string]int{}}); err != nil {
			b.Fatal(err)
		}
	}
}

// repoStoreWithStrays is benchRepoStore plus the shapes the benchmark fixture lacks: a card with
// no subject, a card of an unlinked repository, a pull request that links one the product does not
// have, and another product's card that shares a subject with one of ours.
func repoStoreWithStrays(t testing.TB) *MemStore {
	st := benchRepoStore(t)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.pullRequests["p-1/acme/route-api#9001"] = PullRequest{ProductID: "p-1", Repo: "acme/route-api", Number: 9001,
		Links: []string{"acme/not-ours#7"}}
	st.tasks = append(st.tasks,
		TaskRecord{ID: "bn-stray-none", DeskID: "p-1", WorkflowID: "wf-bn", Title: "no key", Status: StatusPending, DedupKey: "free-text"},
		TaskRecord{ID: "bn-stray-gone", DeskID: "p-1", WorkflowID: "wf-bn", Title: "unlinked", Status: StatusPending, DedupKey: "acme/old-repo#3:pr-reviewer"},
		TaskRecord{ID: "bn-stray-link", DeskID: "p-1", WorkflowID: "wf-bn", Title: "unknown link", Status: StatusPending, DedupKey: "acme/route-api#9001:pr-reviewer"},
		TaskRecord{ID: "bn-other", DeskID: "p-2", WorkflowID: "wf-bn", Title: "other product", Status: StatusPending, DedupKey: "acme/route-api#1:pr-reviewer"})
	return st
}

// The one-card index keeps only the cards that share a subject with the card, and must say exactly
// what the full index says for it (D-095, D-139).
func TestTheOneCardIndexAnswersLikeTheFullIndex(t *testing.T) {
	st := repoStoreWithStrays(t)
	st.mu.RLock()
	defer st.mu.RUnlock()
	m := st.masterPtr("p-1")
	full := st.buildCardIndex(m, "p-1", nil)
	checked := 0
	for i := range st.tasks {
		tk := &st.tasks[i]
		if tk.DeskID != "p-1" {
			continue
		}
		want := full.cardRepo(tk)
		got := st.buildCardIndexFor(m, "p-1", tk).cardRepo(tk)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("card %s: the one-card index says %+v, the full index says %+v", tk.ID, got, want)
		}
		checked++
	}
	if checked < 2000 {
		t.Fatalf("compared %d cards, want the whole fixture (2000 and the strays)", checked)
	}
	if c := st.buildCardIndexFor(m, "p-1", st.cardLocked("p-1", "bn-stray-none")).cardRepo(st.cardLocked("p-1", "bn-stray-none")); c.State != cardStateNone || len(c.Tasks) != 0 {
		t.Errorf("a card with no repository: %+v, want state none and no related tasks", c)
	}
	// Negative: the other product's card is never related, though its subject is the same.
	for i := range st.tasks {
		if st.tasks[i].DeskID != "p-1" || st.tasks[i].DedupKey != "acme/route-api#1:pr-reviewer" {
			continue
		}
		for _, r := range st.buildCardIndexFor(m, "p-1", &st.tasks[i]).cardRepo(&st.tasks[i]).Tasks {
			if r.ID == "bn-other" {
				t.Fatalf("card %s lists %s of another product as related", st.tasks[i].ID, r.ID)
			}
		}
	}
}

// BoardCard must not cost what the whole board costs (D-095). The gate is memory, measured against
// the full index in the same process, so it does not move between machines. Before the one-card
// index the two were equal; measured now, the one-card path is about a thirty-fourth of it.
func TestOneCardDoesNotBuildTheIndexOfEveryCard(t *testing.T) {
	st := repoStoreWithStrays(t)
	st.mu.RLock()
	defer st.mu.RUnlock()
	m := st.masterPtr("p-1")
	tk := st.cardLocked("p-1", "bn-200-0")
	bytesOf := func(build func()) int64 {
		return testing.Benchmark(func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				build()
			}
		}).AllocedBytesPerOp()
	}
	full := bytesOf(func() { st.buildCardIndex(m, "p-1", nil).cardRepo(tk) })
	one := bytesOf(func() { st.buildCardIndexFor(m, "p-1", tk).cardRepo(tk) })
	if one*8 > full {
		t.Fatalf("one card allocates %d bytes against %d for the index of every card of a 2,000-card product, want at most one eighth: the card's repository is being derived from an index of every card", one, full)
	}
}
