package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The menu on a card says why a move is not offered. The server owns the reasons
// (board.go, boardRefusals; BoardCard.Trimmed), so these tests hold them to the
// move table and to the sentences the 409 answers with.

func TestTheBoardRefusalsEqualTheMoveTable(t *testing.T) {
	doc := boardRefusals()
	want := []string{ColReady, ColWorking, ColDone, ColCanceled}
	if !reflect.DeepEqual(doc.Targets, want) {
		t.Fatalf("targets = %v; want %v, the columns some status can be moved to", doc.Targets, want)
	}
	isTarget := map[string]bool{}
	for _, c := range doc.Targets {
		isTarget[c] = true
	}
	for _, s := range taskStatuses() {
		for _, c := range boardColumns {
			if c.ID == columnOf(s) {
				continue
			}
			action, why := legalMove(TaskRecord{Status: s}, c.ID)
			got, has := doc.ByStatus[s][c.ID]
			switch {
			case !isTarget[c.ID] && has:
				t.Errorf("byStatus[%s][%s] is set, but %s is not a target", s, c.ID, c.ID)
			case isTarget[c.ID] && action == "" && (!has || got != why):
				t.Errorf("byStatus[%s][%s] = %q (present %v); want the table's refusal %q", s, c.ID, got, has, why)
			case isTarget[c.ID] && action != "" && has:
				t.Errorf("byStatus[%s][%s] = %q, but the table allows the move (%s)", s, c.ID, got, action)
			}
		}
	}
	for _, c := range []string{ColBacklog, ColNeedsYou, ColBlocked, ColReview, ColFailed} {
		if isTarget[c] {
			t.Errorf("%s is a target; no status can be moved there", c)
		}
	}
}

// gateCardsFixture is a board holding every kind of card the read-time rules trim:
// a gate-held implementation, a design in REVIEW, a design-blocked review.
func gateCardsFixture(t *testing.T) []BoardCard {
	t.Helper()
	f := gateFixtureNew(t)
	design := f.taskOfKind(t, TaskKindDesign)
	review := f.taskOfKind(t, TaskKindReview)
	f.s.mu.Lock()
	for i := range f.s.tasks {
		switch f.s.tasks[i].ID {
		case design:
			f.s.tasks[i].Status = StatusReview
		case review:
			f.s.tasks[i].Status = StatusBlocked
			f.s.tasks[i].BlockReason = ReasonDesignBlocked
		}
	}
	f.s.mu.Unlock()
	b, err := f.s.Board(context.Background(), f.desk)
	if err != nil {
		t.Fatal(err)
	}
	return b.Cards
}

func TestEveryColumnAMenuMayOfferHasAReasonForEveryCard(t *testing.T) {
	doc := boardRefusals()
	cards := gateCardsFixture(t)
	byID := map[string]BoardCard{}
	for _, c := range cards {
		byID[c.ID] = c
	}
	// The unit-defect cards are built from the table, then trimmed like the route does.
	unit := func(id, status, reason string) BoardCard {
		return BoardCard{ID: id, Status: status, Column: columnOf(status), Reason: reason, UnitDefect: true,
			Moves: legalMoves(TaskRecord{Status: status})}
	}
	unitCards := []BoardCard{
		unit("u-done", StatusDone, ""),
		unit("u-run", StatusRunning, ""),
		unit("u-deferred", StatusDeferred, ""),
		unit("u-failed", StatusFailed, ""),
		unit("u-held", StatusBlocked, ReasonUnitHeld),
	}
	for _, admin := range []bool{false, true} {
		all := append([]BoardCard(nil), cards...)
		un := append([]BoardCard(nil), unitCards...)
		trimUnitCards(admin, un)
		all = append(all, un...)
		for _, c := range all {
			own := columnOf(c.Status)
			for _, col := range doc.Targets {
				if col == own {
					continue
				}
				inMoves := false
				for _, m := range c.Moves {
					inMoves = inMoves || m == col
				}
				_, trimmed := c.Trimmed[col]
				if !inMoves && !trimmed && doc.ByStatus[c.Status][col] == "" {
					t.Errorf("admin=%v: card %s (%s) has no move to %s and no reason for it", admin, c.ID, c.Status, col)
				}
				if trimmed {
					if a, _ := legalMove(TaskRecord{Status: c.Status}, col); a == "" {
						t.Errorf("admin=%v: card %s (%s) has trimmed[%s], but the table already refuses it; the table's sentence must win", admin, c.ID, c.Status, col)
					}
				}
			}
		}
		if !admin {
			for _, id := range []string{"u-done", "u-run", "u-deferred"} {
				for _, c := range un {
					if c.ID == id && c.Trimmed[ColCanceled] != "" {
						t.Errorf("%s carries trimmed.canceled %q; the table refused it first", id, c.Trimmed[ColCanceled])
					}
				}
			}
			for _, c := range un {
				if c.ID == "u-failed" && c.Trimmed[ColCanceled] != ErrUnitHeld.Error() {
					t.Errorf("a failed unit-defect card says %q for cancel; want the unit sentence", c.Trimmed[ColCanceled])
				}
			}
		}
	}
	// The gate's three trims, one card each.
	var held, inReview, designBlocked int
	for _, c := range cards {
		switch {
		case c.Status == StatusBlocked && c.Reason == ReasonDesignBlocked:
			designBlocked++
			if c.Trimmed[ColReady] == "" {
				t.Errorf("design-blocked review %s has no trimmed.ready", c.ID)
			}
		case c.Status == StatusBlocked && strings.Contains(c.Trimmed[ColReady], "held by the design gate"):
			held++
		case c.Status == StatusReview && c.Trimmed[ColDone] != "":
			inReview++
		}
	}
	if held == 0 || inReview == 0 || designBlocked == 0 {
		t.Errorf("the fixture exercised %d gate-held, %d design-in-review and %d design-blocked cards; want at least one of each", held, inReview, designBlocked)
	}
}

func TestTheCardActionSentencesHaveOneSource(t *testing.T) {
	srv, _, desk := plannedProduct(t)
	do := func(method, path string) (int, map[string]string) {
		req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		for _, c := range boCookies() {
			req.AddCookie(c)
		}
		w := httptest.NewRecorder()
		srv.routes().ServeHTTP(w, req)
		var body map[string]string
		json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}
	doc := boardRefusals()
	for method, key := range map[string]string{http.MethodPut: "edit", http.MethodDelete: "delete"} {
		code, body := do(method, "/products/"+desk+"/board/cards/x")
		if code != http.StatusConflict || body["reason"] != doc.Actions[key] || body["reason"] == "" {
			t.Errorf("%s answered %d %q; want 409 with refusals.actions.%s = %q", method, code, body["reason"], key, doc.Actions[key])
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/products/"+desk+"/board?paged=1", nil)
	for _, c := range boCookies() {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	srv.routes().ServeHTTP(w, req)
	var paged pagedBoard
	if err := json.Unmarshal(w.Body.Bytes(), &paged); err != nil || !reflect.DeepEqual(paged.Refusals, doc) {
		t.Errorf("the paged document carries refusals %+v (%v); want the table's %+v", paged.Refusals, err, doc)
	}
	// MoveCard's own refusals are those sentences.
	f := gateFixtureNew(t)
	impl := f.taskOfKind(t, TaskKindImplement)
	f.s.mu.RLock()
	rec := f.s.taskByIDLocked(impl)
	_, review := f.s.gateHoldsLocked(rec)
	f.s.mu.RUnlock()
	_, err := f.s.MoveCard(context.Background(), f.desk, impl, CardMove{Column: ColReady})
	if err == nil || !strings.Contains(err.Error(), gateHeldWhy(impl, review)) {
		t.Errorf("a gate-held card unblocked with %v; want the refusal %q", err, gateHeldWhy(impl, review))
	}
}

func TestTheVendoredBoardHasNoEntryPointTheMenuDoesNotCover(t *testing.T) {
	root := filepath.Join("static", "vendor", "sisflow", "board")
	scans := map[string]*regexp.Regexp{
		"data-menu-trigger values": regexp.MustCompile(`menuTrigger:\s*'(\w+)'`),
		"addEventListener events":  regexp.MustCompile(`\.addEventListener\('(\w+)'`),
		"h() listener props":       regexp.MustCompile(`\b(on[A-Z]\w*):`),
	}
	want := map[string][]string{
		"data-menu-trigger values": {"card", "column"},
		"addEventListener events": {"click", "contextmenu", "dblclick", "keydown", "pointercancel", "pointerdown",
			"pointermove", "pointerup", "visibilitychange"},
		"h() listener props": {"onChange", "onClick", "onError", "onInput", "onScroll"},
	}
	found := map[string]map[string]bool{}
	for k := range scans {
		found[k] = map[string]bool{}
	}
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, ".js") {
			return err
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for k, re := range scans {
			for _, m := range re.FindAllStringSubmatch(string(src), -1) {
				found[k][m[1]] = true
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for k, w := range want {
		var got []string
		for v := range found[k] {
			got = append(got, v)
		}
		sort.Strings(got)
		if !reflect.DeepEqual(got, w) {
			t.Errorf("the vendored board's %s are %v; the card menu was audited against %v. "+
				"Re-audit board.js's interception table (design board-card-menu 3.1) and update this set with it", k, got, w)
		}
	}
}
