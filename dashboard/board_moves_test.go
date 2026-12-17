package main

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"
)

// The board's card carries the columns it may be moved to (BoardCard.Moves), and the 409 of a move
// outside that list carries the reason. A card that cannot go to Ready must not list it, and the
// reason the operator reads must be the table's own sentence: on 2026-12-17 an operator dragged a
// policy card from Backlog to Ready and the board showed a generic line the reload wiped.
func TestABoardCardListsOnlyTheMovesTheTableAllowsAndTheRefusalSaysWhy(t *testing.T) {
	srv, s, desk := plannedProduct(t)
	id := productTasks(s, desk)[0].ID
	movesOf := func() []string {
		b, err := s.Board(context.Background(), desk)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range b.Cards {
			if c.ID == id {
				m := append([]string(nil), c.Moves...)
				sort.Strings(m)
				return m
			}
		}
		t.Fatalf("no card %s on the board", id)
		return nil
	}
	has := func(m []string, col string) bool {
		for _, x := range m {
			if x == col {
				return true
			}
		}
		return false
	}

	setStatus(s, id, StatusPending)
	if m := movesOf(); has(m, ColReady) || !has(m, ColCanceled) {
		t.Errorf("a card in Backlog lists the moves %v; want canceled but never ready, which only the scheduler may do", m)
	}
	w := boardPut(t, srv, "/products/"+desk+"/board/cards/"+id+"/move", `{"column":"`+ColReady+`"}`)
	var body map[string]string
	json.Unmarshal(w.Body.Bytes(), &body)
	want := "the scheduler moves work between backlog and ready, by its dependencies"
	if w.Code != http.StatusConflict || body["reason"] != want {
		t.Errorf("dragging a Backlog card to Ready answered %d %v; want 409 with the reason %q", w.Code, body, want)
	}

	setStatus(s, id, StatusFailed)
	if m := movesOf(); !has(m, ColReady) {
		t.Errorf("a failed card lists the moves %v; want ready, the retry", m)
	}
	setStatus(s, id, StatusDone)
	if m := movesOf(); len(m) != 0 {
		t.Errorf("a done card lists the moves %v; want none, a finished task is not moved", m)
	}
	w = boardPut(t, srv, "/products/"+desk+"/board/cards/"+id+"/move", `{"column":"`+ColReady+`"}`)
	json.Unmarshal(w.Body.Bytes(), &body)
	if w.Code != http.StatusConflict || !strings.Contains(body["reason"], "is finished; plan a new task instead") {
		t.Errorf("dragging a done card to Ready answered %d %v; want 409 saying the task is finished", w.Code, body)
	}
}
