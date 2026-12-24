package main

import (
	"context"
	"fmt"
	"reflect"
	"testing"
)

const tallyNow = int64(1_800_000_000)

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
