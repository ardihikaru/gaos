package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"sort"
)

// What a posted review found, kept as data (D-163, docs/designs/analytics.md §3). A finding used to exist only
// inside the reviewer's reply, which the start does not load; the Analytics page reads these rows instead.

// TallyFinding is one posted finding that cites a coding policy.
type TallyFinding struct {
	Code string `json:"c"`
	Path string `json:"p,omitempty"` // at most 300 bytes
}

// ReviewTally is one posted reviewer card.
type ReviewTally struct {
	ID, ProductID, Repo string // ID is the card's id; Repo is owner/repo as the card's key has it
	Number, Round       int
	Author              string         // the forge login, "" when not known; never a name
	NoAuthor            bool           // nobody can say any more: final
	Auto                bool           // opened by GAOS or a bot, not by a person
	Catalog             bool           // the review had a policy catalog
	Unread              bool           // an old review whose reply or prompt is gone
	At                  int64          // the end of the card's last run
	Findings            []TallyFinding // at most 100
}

const (
	tallyFindingMax = 100
	tallyPathMax    = 300 // bytes
	tallyPage       = 500 // rows one start-up query reads
	tallyBatch      = 10  // rows the pass saves at a time
	tallyStrikes    = 3   // failures before a card is left until the next start
	tallyKeepMonths = 24  // how long a row keeps its author
)

func (r ReviewTally) Clone() ReviewTally {
	r.Findings = slices.Clone(r.Findings)
	return r
}

// ---- MemStore ----

// ReviewTallies are every row, ordered by id.
func (s *MemStore) ReviewTallies(ctx context.Context) ([]ReviewTally, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ReviewTally, 0, len(s.reviewTallies))
	for _, r := range s.reviewTallies {
		out = append(out, r.Clone())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// SaveReviewTallies replaces the rows with the same ids. It emits no event: a row is derived data (D-163).
func (s *MemStore) SaveReviewTallies(ctx context.Context, rows []ReviewTally) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var res Result
	for _, r := range rows {
		s.putTallyLocked(r)
		res.ReviewTallies = append(res.ReviewTallies, r.Clone())
	}
	return res, nil
}

func (s *MemStore) putTallyLocked(r ReviewTally) {
	if s.reviewTallies == nil {
		s.reviewTallies = map[string]ReviewTally{}
	}
	s.reviewTallies[r.ID] = r.Clone()
}

func (s *MemStore) restoreReviewTallies(rows []ReviewTally) {
	for _, r := range rows {
		s.putTallyLocked(r)
	}
}

// ---- ArcadeStore ----

func (s *ArcadeStore) ReviewTallies(ctx context.Context) ([]ReviewTally, error) {
	return s.proj.ReviewTallies(ctx)
}

func (s *ArcadeStore) SaveReviewTallies(ctx context.Context, rows []ReviewTally) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.SaveReviewTallies(ctx, rows) })
}

func (s *ArcadeStore) writeReviewTally(ctx context.Context, tx *ArcadeTx, r ReviewTally) error {
	findings, err := json.Marshal(r.Findings)
	if err != nil {
		return err
	}
	return s.upsert(ctx, tx, "ReviewTally", r.ID, map[string]any{
		"productId": r.ProductID, "repo": r.Repo, "number": r.Number, "round": r.Round, "author": r.Author,
		"noAuthor": r.NoAuthor, "auto": r.Auto, "catalog": r.Catalog, "unread": r.Unread, "reviewedAt": r.At,
		"findingsJSON": string(findings),
	})
}

// loadReviewTallies reads every row, a page at a time: one query for a whole history once ran the database out
// of heap (loadSlices). The parameter cannot be called after: ArcadeDB reserves that word.
func (s *ArcadeStore) loadReviewTallies(ctx context.Context) ([]ReviewTally, error) {
	var out []ReviewTally
	for after := ""; ; {
		var rows []struct {
			ID, ProductID, Repo, Author     string
			Number, Round                   int
			NoAuthor, Auto, Catalog, Unread bool
			ReviewedAt                      int64
			FindingsJSON                    string
		}
		if err := s.arc.Query(ctx, fmt.Sprintf(
			`SELECT id, productId, repo, number, round, author, noAuthor, auto, catalog, unread, reviewedAt, findingsJSON
			 FROM ReviewTally WHERE tenantId = :t AND id > :lastId ORDER BY id LIMIT %d`, tallyPage),
			map[string]any{"t": s.tenant, "lastId": after}, &rows); err != nil {
			return nil, err
		}
		for _, r := range rows {
			t := ReviewTally{ID: r.ID, ProductID: r.ProductID, Repo: r.Repo, Number: r.Number, Round: r.Round, Author: r.Author,
				NoAuthor: r.NoAuthor, Auto: r.Auto, Catalog: r.Catalog, Unread: r.Unread, At: r.ReviewedAt}
			if r.FindingsJSON != "" {
				if err := json.Unmarshal([]byte(r.FindingsJSON), &t.Findings); err != nil {
					// Derived data must not stop the start: without its row, the pass reads the review again.
					log.Printf("analytics: the row of %s is unreadable and is made again", r.ID)
					continue
				}
			}
			out = append(out, t)
		}
		if len(rows) < tallyPage {
			return out, nil
		}
		after = rows[len(rows)-1].ID
	}
}

// ---- the past ----

func (readOnly) SaveReviewTallies(context.Context, []ReviewTally) (Result, error) {
	return Result{}, reject(replayRefusal)
}
