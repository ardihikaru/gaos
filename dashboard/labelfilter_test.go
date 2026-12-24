package main

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// The label filter, the legend and the label chips of the two pages (D-158, docs/designs/re-review-labels.md
// §7). Names are invented (D-085).

// labelStore is product p-1 following loop/laundry-api with one open review row and one reviewer card per
// label set; the cards are lf-1, lf-2, …
func labelStore(t *testing.T, sets ...[]string) (*server, *MemStore) {
	t.Helper()
	srv, _ := newTestServer(t)
	st := NewMemStore(1)
	srv.store = st
	st.mu.Lock()
	defer st.mu.Unlock()
	m := st.masterPtr("p-1")
	m.Repos = append(m.Repos, "loop/laundry-api")
	now := time.Now().Unix()
	for i, ls := range sets {
		n := i + 1
		id := fmt.Sprintf("lf-%d", n)
		k := pullRequestKey("p-1", "loop/laundry-api", n)
		st.pullRequests[k] = PullRequest{Key: k, ProductID: "p-1", Repo: "loop/laundry-api", Number: n, Kind: PRKindReview, State: PRStateOpen,
			Title: "change " + id, TaskID: id, OpenedAt: now - int64(n), Labels: ls, LabelsSeen: ls}
		st.tasks = append(st.tasks, TaskRecord{ID: id, DeskID: "p-1", Title: "Review " + id, Status: StatusReady, Role: "pr-reviewer", Rank: n,
			DedupKey: fmt.Sprintf("loop/laundry-api#%d:%s", n, prJobReviewer), Labels: []string{LabelPRReviewAuto}})
	}
	return srv, st
}

// labelCounts are the counts a page's checklist prints.
func labelCounts(body string) map[string]string {
	out := map[string]string{}
	for _, m := range regexp.MustCompile(`data-count="([^"]+)">([^<]*)<`).FindAllStringSubmatch(body, -1) {
		out[html.UnescapeString(m[1])] = m[2]
	}
	return out
}

// TC-1416
func TestTheLabelFilterMatchesAndCounts(t *testing.T) {
	round1, round2 := []string{LabelAIAssisted, LabelReReview1}, []string{LabelAIAssisted}
	srv, st := labelStore(t, round1, round1, round2, round2, append([]string{LabelAIUnitTestWorker}, round2...),
		[]string{LabelAIInitialReview, LabelReReview2}, nil)
	link := func(names ...string) string { return url.Values{"label": names}.Encode() }
	for _, c := range []struct {
		name, query string
		want        []int
		counts      map[string]string
	}{
		{"no label", "", []int{1, 2, 3, 4, 5, 6, 7}, map[string]string{LabelAIAssisted: "5", LabelReReview1: "2", LabelReReview2: "1", LabelAIAutomationWorker: "0"}},
		// The example of §7: the choice of its own group does not count, the other groups' does.
		{"one label", link(LabelAIAssisted), []int{1, 2, 3, 4, 5}, map[string]string{LabelAIAssisted: "5", LabelReReview1: "2", LabelReReview2: "0"}},
		{"one group: any", link(LabelReReview1, LabelReReview2), []int{1, 2, 6}, map[string]string{LabelReReview1: "2", LabelReReview2: "1", LabelAIInitialReview: "1", LabelAIAssisted: "2"}},
		{"two groups: all", link(LabelAIAssisted, LabelReReview1), []int{1, 2}, map[string]string{LabelAIAssisted: "2", LabelReReview1: "2", LabelReReview2: "0", LabelAIUnitTestWorker: "0"}},
		{"three groups, none", link(LabelAIAssisted, LabelAIUnitTestWorker, LabelReReview1), nil, map[string]string{LabelAIAssisted: "0", LabelReReview1: "0", LabelAIUnitTestWorker: "0"}},
		{"unknown names", link("wontfix", "ai-assisted,#1-re-review", "severity:high"), []int{1, 2, 3, 4, 5, 6, 7}, map[string]string{LabelAIAssisted: "5"}},
		{"unknown beside known", link("wontfix", LabelReReview2), []int{6}, map[string]string{LabelReReview2: "1"}},
	} {
		// The Pull requests page.
		prs := prSection(do(t, srv, "GET", "/ui/bo/prs?"+c.query, nil, boCookies()...).Body.String())
		var got []int
		for n := 1; n <= 7; n++ {
			if strings.Contains(prs, fmt.Sprintf(`data-af-row="pr:p-1/loop/laundry-api#%d"`, n)) {
				got = append(got, n)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: the Pull requests page lists %v, want %v", c.name, got, c.want)
		}
		// The Board, over the seeded cards alone.
		q, _ := parseBoardQuery(boardReq("/x?role=pr-reviewer&"+c.query, "", ""))
		p, err := st.BoardPage(context.Background(), "p-1", q, BoardWindow{Text: "Review lf-"})
		if err != nil || p.Matched != len(c.want) {
			t.Errorf("%s: the Board matches %d cards (%v), want %d", c.name, p.Matched, err, len(c.want))
		}
		seen := labelCounts(prs)
		for l, want := range c.counts {
			if seen[l] != want || fmt.Sprint(p.LabelN[l]) != want {
				t.Errorf("%s: %s counts %s on the Pull requests page and %d on the Board, want %s", c.name, l, seen[l], p.LabelN[l], want)
			}
		}
	}
	// The other filters narrow the counts, on both pages.
	if n := labelCounts(prSection(do(t, srv, "GET", "/ui/bo/prs?state=merged", nil, boCookies()...).Body.String()))[LabelAIAssisted]; n != "0" {
		t.Errorf("under Merged, where there is no row, ai-assisted counts %s, want 0", n)
	}
	if p, _ := st.BoardPage(context.Background(), "p-1", BoardQuery{}, BoardWindow{Text: "Review lf-2"}); p.LabelN[LabelAIAssisted] != 1 {
		t.Errorf("a search for one card counts ai-assisted %d times, want 1", p.LabelN[LabelAIAssisted])
	}
	// A card label is a group like the others.
	if p, _ := st.BoardPage(context.Background(), "p-1", BoardQuery{Labels: labelChoiceOf([]string{LabelReReview2, LabelPRReviewAuto})}, BoardWindow{}); p.Matched != 1 {
		t.Errorf("#2-re-review with pr-review:auto matches %d cards, want 1", p.Matched)
	}
}

// TC-1417
func TestTheLabelFilterIsInEveryAddress(t *testing.T) {
	var sets [][]string
	for range 12 {
		sets = append(sets, []string{LabelAIAssisted, LabelReReview1})
	}
	srv, st := labelStore(t, sets...)
	want := labelChoiceOf([]string{LabelReReview1, LabelAIAssisted, LabelPRReviewAuto})
	if want != "ai-assisted,#1-re-review,pr-review:auto" {
		t.Fatalf("the choice is %q; it is in list order", want)
	}
	for _, c := range []struct {
		name, url, state string
		want             labelChoice
	}{
		{"round trip", "/x?" + BoardQuery{Labels: want}.Encode(), "", want},
		{"an old link", "/x?label=" + url.QueryEscape(LabelPRReviewAuto), "", LabelPRReviewAuto},
		{"twice the same", "/x?label=ai-assisted&label=ai-assisted", "", LabelAIAssisted},
		{"another letter case", "/x?label=AI-Assisted", "", LabelAIAssisted},
		{"unknown", "/x?label=nope&label=ai-assisted&label=", "", LabelAIAssisted},
		{"the state header", "/x", "label=ai-assisted&label=%231-re-review", "ai-assisted,#1-re-review"},
		{"the address wins", "/x?label=ai-assisted", "label=%231-re-review", LabelAIAssisted},
		{"the address wins, empty", "/x?label=", "label=%231-re-review", ""},
	} {
		if q, _ := parseBoardQuery(boardReq(c.url, c.state, "")); q != (BoardQuery{Labels: c.want}) {
			t.Errorf("%s: parsed %+v, want the labels %q alone", c.name, q, c.want)
		}
	}
	// Every label that can be offered, beside the rest of a full state header.
	var all []string
	for _, l := range aiLabels {
		all = append(all, l.Name)
	}
	for _, l := range cardLabels {
		all = append(all, l.Name)
	}
	if len(all) != 23 {
		t.Fatalf("%d labels can be offered, want 23", len(all))
	}
	state := url.Values{"label": all, "role": {strings.Repeat("r", 100)}, "shown": {strings.Repeat("s", boardMaxPairs)}, "rev": {strings.Repeat("v", boardMaxPairs)}}.Encode()
	if q, _ := parseBoardQuery(boardReq("/x", state, "")); len(q.Labels.names()) != 23 {
		t.Errorf("a state header of %d bytes with all 23 labels gave %d of them", len(state), len(q.Labels.names()))
	}

	// Every link of the Pull requests page keeps the choice, except those that change it. '#' is escaped:
	// bare, it would end the address.
	const enc = "label=ai-assisted&label=%231-re-review"
	body := prSection(do(t, srv, "GET", "/ui/bo/prs?"+enc+"&open=pr:p-1/loop/laundry-api%231", nil, boCookies()...).Body.String())
	links := regexp.MustCompile(`(?:href|hx-get)="((?:ui/bo/)?prs[^"]*)"`).FindAllStringSubmatch(body, -1)
	kept, dropped := map[string]int{}, 0
	for _, m := range links {
		a := html.UnescapeString(m[1])
		if strings.Contains(a, "#") {
			t.Errorf("the address %q carries a bare '#'", a)
		}
		if strings.Contains(a, "prs/queue") {
			continue // the AI work queue follows the product filter only (D-172)
		}
		if !strings.Contains(a, enc) {
			dropped++
			continue
		}
		for _, k := range []string{"/live?", "/drawer?", "page=2", "state=merged", "open="} {
			if strings.Contains(a, k) {
				kept[k]++
			}
		}
	}
	for _, k := range []string{"/live?", "/drawer?", "page=2", "state=merged", "open="} {
		if kept[k] == 0 {
			t.Errorf("no link with %q keeps the chosen labels", k)
		}
	}
	// Two chips lose one label each and "Clear filters" both, each as href and hx-get; the form sends its own.
	if dropped != 7 {
		t.Errorf("%d addresses of the page do not carry both labels, want 7: two chips, Clear filters and the form", dropped)
	}
	for _, s := range []string{`href="prs?label=%231-re-review"`, `href="prs?label=ai-assisted"`} {
		if !strings.Contains(body, s) {
			t.Errorf("no chip leads to %s", s)
		}
	}

	// The Board: the table's pages and sorts, the chips, "Clear filters", and the address of a live answer.
	p, err := st.BoardPage(context.Background(), "p-1", BoardQuery{View: "table", Labels: want}, BoardWindow{})
	if err != nil {
		t.Fatal(err)
	}
	bv := boardView(p, "kos", 0)
	next := ""
	if bv.Pager.Next != nil {
		next = bv.Pager.Next.Href
	}
	for name, a := range map[string]string{"the next page": next, "a sort": bv.Sorts[0].Href, "the board view": bv.BoardHref} {
		if !strings.Contains(a, enc) || strings.Contains(a, "#") {
			t.Errorf("%s is %q; it lacks the chosen labels, escaped", name, a)
		}
	}
	if strings.Contains(bv.ResetHref, "label=") || !strings.Contains(bv.ResetGet, "&label=&") || !strings.Contains(bv.ResetGet, "&severity=&") {
		t.Errorf("Clear filters leads to %q by %q; it must clear the labels and the severity", bv.ResetHref, bv.ResetGet)
	}
	if n := len(bv.Labels.Chosen); n != 3 || strings.Contains(bv.Labels.Chosen[1].Get, "%231") || !strings.Contains(bv.Labels.Chosen[1].Get, "label=ai-assisted") {
		t.Errorf("the chip of #1-re-review leads to %+v (of %d); it removes that label alone", bv.Labels.Chosen, n)
	}
	if one := (labelChoice(LabelAIAssisted)).without(LabelAIAssisted).param(); one != "label=" {
		t.Errorf("removing the last label asks for %q; an empty label= is what clears it", one)
	}
	slug, _ := srv.productSlug(context.Background(), "p-1")
	w := boardHX(t, srv, "GET", "/products/p-1/board/live?"+enc, map[string]string{"HX-Current-URL": "http://example.com/p/" + slug + "/board"})
	if a := w.Header().Get("HX-Replace-Url"); !strings.Contains(a, enc) {
		t.Errorf("a live answer sets the address %q, want one with %s", a, enc)
	}
}

// TC-1418
func TestBothPagesPrintTheLabelFilterAndTheLegend(t *testing.T) {
	srv, _ := labelStore(t, []string{LabelAIAssisted})
	board := do(t, srv, "GET", "/products/p-1?tab=board", nil, boCookies()...).Body.String()
	prs := prSection(do(t, srv, "GET", "/ui/bo/prs", nil, boCookies()...).Body.String())
	for page, body := range map[string]string{"the Board": board, "the Pull requests page": prs} {
		i := strings.Index(body, `id="labelLegend"`)
		if i < 0 || strings.Count(body, `id="labelFilter"`) != 1 {
			t.Fatalf("%s lacks the legend or has not exactly one filter", page)
		}
		if !strings.Contains(body, "Labels of one group: any of them. Different groups: all of them.") {
			t.Errorf("%s does not print the rule in the checklist", page)
		}
		if regexp.MustCompile(`<details[^>]*id="labelLegend"[^>]* open`).MatchString(body) {
			t.Errorf("%s opens the legend by itself", page)
		}
		legend := body[i : i+strings.Index(body[i:], "</details>")]
		for _, l := range aiLabels {
			by := "Added by GAOS."
			if l.Developer {
				by = "Added by a developer. Add it on GitHub."
			}
			if want := html.EscapeString(l.Text) + `. <span class="lg-by">` + by; !strings.Contains(legend, want) {
				t.Errorf("the legend of %s does not explain %s with %q", page, l.Name, want)
			}
			if !strings.Contains(body, `name="label" value="`+l.Name+`"`) {
				t.Errorf("%s does not offer %s", page, l.Name)
			}
		}
		if got := strings.Contains(legend, "Card labels in GAOS"); got != (page == "the Board") {
			t.Errorf("%s: the card labels' part of the legend is there: %v", page, got)
		}
		// The checklist holds its refresh back.
		if page != "the Board" && !strings.Contains(body, `#labelPop:popover-open`) {
			t.Errorf("%s refreshes while the checklist is open", page)
		}
	}
	for _, l := range cardLabels {
		if !strings.Contains(board, "<dd>"+html.EscapeString(l.Text)+".</dd>") {
			t.Errorf("the Board's legend does not explain %s", l.Name)
		}
	}
	if !strings.Contains(staticFile(t, "live.js"), `function menuOpen() { return !!document.querySelector("#boSheet .bo-pop:popover-open, #labelPop:popover-open"); }`) {
		t.Error("live.js no longer waits for the checklist")
	}
	// The legend is outside what the 30 s refresh replaces.
	if strings.Index(prs, `id="labelLegend"`) > strings.Index(prs, `id="prsLive"`) {
		t.Error("the legend of the Pull requests page is inside #prsLive: the refresh would close it")
	}
	if live := do(t, srv, "GET", "/products/p-1/board/live", nil, boCookies()...).Body.String(); strings.Contains(live, `id="labelLegend"`) || !strings.Contains(live, `id="labelFilter" hx-swap-oob="true"`) {
		t.Error("the Board's live answer must bring the counts and leave the legend alone")
	}
	// Offered: the card labels some card has, never the severity; none on the Pull requests page.
	if !strings.Contains(board, `name="label" value="`+LabelPRReviewAuto+`"`) {
		t.Error("the Board does not offer a label a card has")
	}
	for _, l := range []string{LabelSourcePolicy, LabelSeverityHigh} {
		if strings.Contains(board, `name="label" value="`+l+`"`) {
			t.Errorf("the Board offers %s, which no card has or which has its own filter", l)
		}
	}
	if strings.Contains(prs, `name="label" value="`+LabelPRReviewAuto+`"`) {
		t.Error("the Pull requests page offers a card label")
	}
	// Every chip can be read: 4.5:1 at least, in both themes, because it is filled.
	for _, l := range aiLabels {
		a, b := luminance(l.Color), luminance(inkOn(l.Color))
		if ratio := (max(a, b) + 0.05) / (min(a, b) + 0.05); ratio < 4.5 {
			t.Errorf("%s: %s on %s has a contrast of %.2f, want 4.5", l.Name, inkOn(l.Color), l.Color, ratio)
		}
	}
	if inkOn("fbca04") != "000000" || inkOn("5319e7") != "ffffff" {
		t.Errorf("yellow takes %s and violet %s; want black and white", inkOn("fbca04"), inkOn("5319e7"))
	}
}

// TC-1419
func TestACardAndARowShowTheirLabels(t *testing.T) {
	four := []string{LabelAIAssisted, LabelAIUnitTestWorker, LabelAIInitialReview, LabelReReview1}
	srv, st := labelStore(t, four, nil)
	chip := func(name string) string {
		c := labelChips([]string{name})[0]
		return fmt.Sprintf(`<span class="lb" style="background:#%s;color:#%s">%s</span>`, c.Color, c.Ink, name)
	}
	const more = `<span class="lb-more mono" title="#1-re-review"><span aria-hidden="true">+1</span><span class="sr-only">and #1-re-review</span></span>`
	board := do(t, srv, "GET", "/products/p-1?tab=board", nil, boCookies()...).Body.String()
	card := func(id string) string {
		i := strings.Index(board, `data-card="`+id+`"`)
		if i < 0 {
			t.Fatalf("the Board has no card %s", id)
		}
		return board[i : i+strings.Index(board[i:], "board-move")]
	}
	list := func() string { return prSection(do(t, srv, "GET", "/ui/bo/prs", nil, boCookies()...).Body.String()) }
	prs := list()
	row := prs[strings.Index(prs, `data-af-row="pr:p-1/loop/laundry-api#1"`):]
	row = row[:strings.Index(row, "</tr>")]
	for where, s := range map[string]string{"a card": card("lf-1"), "a row": row} {
		for _, l := range four[:3] {
			if !strings.Contains(s, chip(l)) {
				t.Errorf("%s does not show %s in its colour", where, l)
			}
		}
		if strings.Contains(s, chip(LabelReReview1)) || !strings.Contains(s, more) {
			t.Errorf("%s must show three labels, then +1 that names the fourth", where)
		}
	}
	if strings.Contains(card("lf-2"), `class="lb`) {
		t.Error("a card whose pull request has no label shows one")
	}
	if !strings.Contains(row, `title="The review before it is not finished.">re-review waiting</span>`) {
		t.Error("a row whose label asks for a round with no card does not say that it waits, and why")
	}
	drawer := prSection(do(t, srv, "GET", "/ui/bo/prs?open=pr:p-1/loop/laundry-api%231", nil, boCookies()...).Body.String())
	if i := strings.Index(drawer, `id="prsDrawer"`); i < 0 || !strings.Contains(drawer[i:], chip(LabelReReview1)) || strings.Contains(drawer[i:], `lb-more`) {
		t.Error("the drawer must show all labels")
	}
	// The table and the client board.
	if tb := do(t, srv, "GET", "/products/p-1?tab=board&view=table", nil, boCookies()...).Body.String(); !strings.Contains(tb, chip(LabelAIAssisted)) {
		t.Error("the table does not show a pull request's label")
	}
	if doc := do(t, srv, "GET", "/products/p-1/board?paged=1", nil, boCookies()...).Body.String(); !strings.Contains(doc, `"prLabels":[{"name":"ai-assisted","color":"ededed","ink":"000000"}`) {
		t.Error("the client board's document lacks the labels with their colours")
	}

	// A label that was added sends the card's column again, and no other.
	first := columnsIn(board)
	ctx := context.Background()
	if _, err := st.AdvancePullRequest(ctx, "p-1", pullRequestKey("p-1", "loop/laundry-api", 2), PRFields{State: PRStateOpen, Labels: []string{LabelReReview2}, LabelsRead: true}); err != nil {
		t.Fatal(err)
	}
	got := columnsIn(boardHX(t, srv, "GET", "/products/p-1/board/live", map[string]string{boardStateHeader: stateOf(first, "")}).Body.String())
	if len(got) != 1 || got[ColReady][0] == "" {
		t.Errorf("after a new label the live answer has the columns %v, want Ready alone", got)
	}
	if c, err := st.BoardCard(ctx, "p-1", "lf-2"); err != nil || len(c.PRLabels) != 1 || c.PRLabels[0].Name != LabelReReview2 {
		t.Errorf("one card alone has the labels %v (%v), want #2-re-review", c.PRLabels, err)
	}

	// The waiting chip goes when the round has its card, and never shows on a closed pull request.
	st.mu.Lock()
	st.tasks = append(st.tasks, TaskRecord{ID: "lf-1b", DeskID: "p-1", Title: "Review 2", Status: StatusReady, Role: "pr-reviewer", DedupKey: "loop/laundry-api#1:" + prJobReviewer + "-r2"})
	k := pullRequestKey("p-1", "loop/laundry-api", 2)
	r := st.pullRequests[k]
	r.State = PRStateClosed
	st.pullRequests[k] = r
	st.mu.Unlock()
	if body := prSection(do(t, srv, "GET", "/ui/bo/prs?state=all", nil, boCookies()...).Body.String()); strings.Contains(body, "re-review waiting") {
		t.Error("a round that has a card, or a closed pull request, still reads as waiting")
	}
	st.mu.Lock()
	r.State, r.Kind = PRStateOpen, PRKindQA
	st.pullRequests[k] = r
	st.mu.Unlock()
	if body := prSection(do(t, srv, "GET", "/ui/bo/prs?state=all", nil, boCookies()...).Body.String()); strings.Contains(body, "re-review waiting") {
		t.Error("a QA tool's pull request, which GAOS does not review again, reads as waiting")
	}

	// What GAOS put on a fix pull request, and the pull request of a repository card.
	for _, c := range []struct {
		name string
		fx   FixPR
		d    Defect
		want string
	}{
		{"a fix", FixPR{Repo: "loop/laundry-api"}, Defect{}, "ai-assisted"},
		{"a unit defect's fix", FixPR{Repo: "loop/laundry-api"}, Defect{Kind: DefectKindUnit}, "ai-assisted,ai-unit-test-worker"},
		{"no repository", FixPR{}, Defect{}, ""},
	} {
		if s := strings.Join(fixRowLabels(c.fx, c.d), ","); s != c.want {
			t.Errorf("%s has the labels %q, want %q", c.name, s, c.want)
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	rc := TaskRecord{ID: "rc-1", DeskID: "p-1", DedupKey: repositoryTaskKey(strings.Repeat("a", 32), "loop/laundry-api")}
	batch, repo, ok := repositoryTaskParts(rc.DedupKey)
	if !ok {
		t.Fatalf("the key %q is not a repository card's", rc.DedupKey)
	}
	entry := repositoryTaskEntry{repositoryTaskTarget: repositoryTaskTarget{Repository: repo}, Card: "rc-1", PR: &repositoryPR{Number: 1}}
	st.repositoryBatches = map[string]repositoryTaskBatch{batch: {ID: batch, Product: "p-1", Entries: []repositoryTaskEntry{entry}}}
	ix := st.buildCardIndex(st.masterPtr("p-1"), "p-1", nil)
	if ls := st.cardPRLabelsLocked(&rc, ix.prRow); !slices.Equal(ls, four) {
		t.Errorf("a repository card shows %v, want its pull request's labels %v", ls, four)
	}
}

// TC-1420
func TestTheLabelsWriteNothingInAReplay(t *testing.T) {
	srv, st := labelStore(t, []string{LabelAIAssisted, LabelReReview1})
	ctx := context.Background()
	state := func() string {
		st.mu.RLock()
		defer st.mu.RUnlock()
		b, err := json.Marshal([]any{st.tasks, st.pullRequests, len(st.events)})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	before, ro := state(), readOnly{st}
	key := pullRequestKey("p-1", "loop/laundry-api", 1)
	for name, write := range map[string]func() (Result, error){
		"NoteAddedLabels": func() (Result, error) { return ro.NoteAddedLabels(ctx, "p-1", key, []string{LabelReReview2}) },
		"AdvancePullRequest": func() (Result, error) {
			return ro.AdvancePullRequest(ctx, "p-1", key, PRFields{State: PRStateOpen, LabelsRead: true})
		},
		"PlanRequestedReview": func() (Result, error) {
			id, res, err := ro.PlanRequestedReview(ctx, "p-1", "loop", "laundry-api", 1, 2, false)
			if id != "" {
				t.Errorf("a replay planned the card %s", id)
			}
			return res, err
		},
		"FinishReReviewed": func() (Result, error) { return ro.FinishReReviewed(ctx, "p-1", "loop/laundry-api", 1, 2) },
	} {
		if res, err := write(); err == nil || len(res.NewEvents) > 0 {
			t.Errorf("%s in a replay answered %v with %d events, want a refusal", name, err, len(res.NewEvents))
		}
	}
	// Reading the two pages plans nothing either, although a label asks for a review.
	for _, path := range []string{"/ui/bo/prs?label=ai-assisted", "/ui/bo/prs/live", "/products/p-1?tab=board&label=ai-assisted", "/products/p-1/board/live"} {
		if w := do(t, srv, "GET", path, nil, boCookies()...); w.Code != 200 {
			t.Errorf("GET %s answered %d", path, w.Code)
		}
	}
	if state() != before {
		t.Error("the cards, the rows or the events changed")
	}
}
