package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"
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

// ---- reading a review ----

// tallyFindings are the findings of a review body that cite a coding policy of known.
func tallyFindings(severity, body string, known map[string]string) []TallyFinding {
	_, items := reviewItems(body)
	var out []TallyFinding
	for _, it := range items {
		if sev := headSeverity(it); severity == "none" && (sev == "" || sev == "none") {
			continue // what was checked, not a finding, as in sortReview
		}
		id := findingCitation(it, known)
		if _, ok := known[id]; !ok || !policyNumberRe.MatchString(id) {
			continue
		}
		path, _, _, _ := itemAnchor(it[0])
		if out = append(out, TallyFinding{Code: id, Path: capBytes(path, tallyPathMax)}); len(out) == tallyFindingMax {
			break
		}
	}
	return out
}

// tallyOf is the row of a reviewer card before its review is read.
func tallyOf(t TaskRecord, repo string, n int) ReviewTally {
	round, _ := reviewRound(&t)
	return ReviewTally{ID: t.ID, ProductID: t.DeskID, Repo: repo, Number: n, Round: round}
}

// lastRunEnd is the end of a card's last run, else its start; 0 when neither is known.
func lastRunEnd(ctx context.Context, st Store, taskID string) int64 {
	runs, err := st.Runs(ctx, taskID)
	if err != nil || len(runs) == 0 {
		return 0
	}
	last := runs[len(runs)-1]
	if last.EndedAt == 0 {
		return last.StartedAt
	}
	return last.EndedAt
}

// storedAuthor is the login GAOS already read for a pull request, or "".
func storedAuthor(ctx context.Context, st Store, r ReviewTally) string {
	prs, _ := st.PullRequests(ctx, r.ProductID)
	key := pullRequestKey(r.ProductID, r.Repo, r.Number)
	for _, pr := range prs {
		if pr.Key == key {
			return pr.Author
		}
	}
	return ""
}

// openedByGAOS reports whether a record of GAOS names the row's pull request, or its author is a bot. A branch
// name never counts: the author chooses it.
func openedByGAOS(ctx context.Context, st Store, r ReviewTally) bool {
	if strings.HasSuffix(strings.ToLower(r.Author), "[bot]") {
		return true
	}
	recs, _ := st.FixPRs(ctx, r.ProductID)
	for _, f := range recs {
		if f.Number == r.Number && strings.EqualFold(f.Repo, r.Repo) && !isRevisionKey(f.DefectKey) {
			return true
		}
	}
	g, ok := st.(interface {
		repositoryCardOfPull(productID, ref string) (repositoryCard, bool)
	})
	if ok {
		_, ok = g.repositoryCardOfPull(r.ProductID, aiPRRef(r.Repo, r.Number))
	}
	return ok
}

// saveTally keeps what a review that just reached the forge found. A failure never stops the review: the pass
// finds the card without a row.
func (p *prReviewer) saveTally(ctx context.Context, t TaskRecord, repo string, n int, rv prReview, facts *policyFacts, login string) {
	r := tallyOf(t, repo, n)
	if r.At = lastRunEnd(ctx, p.st, t.ID); r.At == 0 {
		r.At = autoFixNow()
	}
	if facts != nil {
		r.Catalog, r.Findings = true, tallyFindings(rv.Severity, rv.Body, facts.IDs)
	}
	if r.Author = afLineText(login, 60); r.Author == "" {
		r.Author = storedAuthor(ctx, p.st, r)
	}
	r.Auto = openedByGAOS(ctx, p.st, r)
	if _, err := p.st.SaveReviewTallies(ctx, []ReviewTally{r}); err != nil {
		p.logf("prreview: the analytics row of %s could not be saved: %v", t.ID, err)
	}
}

// ---- the pass over old reviews ----

// pullReader is the one forge read the pass makes. *forges implements it.
type pullReader interface {
	pullRequest(ctx context.Context, owner, repo string, number int) (ghPR, error)
}

// tallyAuthor is the forge's answer about one pull request; gone: it will never name an author.
type tallyAuthor struct {
	login string
	gone  bool
}

// tallyPasser gives a row to every posted review that has none, and keeps the authors' retention. One
// goroutine runs it; only Missing is read by others.
type tallyPasser struct {
	st   Store
	rd   pullReader // nil: authors come from the store alone
	logf func(string, ...any)

	first, every, pause time.Duration
	readsMax            int // forge reads of one pass; the token also serves the reviews

	strikes map[string]int               // failures by card
	authors map[string]tallyAuthor       // the final answers by pull request
	reads   int                          // left in this pass
	tried   map[string]bool              // asked in this pass
	denied  map[string]bool              // repositories the token may not read, in this pass
	refused map[string]bool              // forges that ended their reads for this pass; each has its own token
	stored  map[string]map[string]string // the stored authors of a product by pull request, read once a pass

	missing atomic.Int64
}

func newTallyPasser(st Store, logf func(string, ...any)) *tallyPasser {
	return &tallyPasser{st: st, logf: logf, first: 30 * time.Second, every: 10 * time.Minute, pause: time.Second,
		readsMax: 100, strikes: map[string]int{}, authors: map[string]tallyAuthor{}}
}

// Missing is how many posted reviews have no row yet.
func (p *tallyPasser) Missing() int {
	if p == nil {
		return 0
	}
	return int(p.missing.Load())
}

func (p *tallyPasser) loop(ctx context.Context) {
	if _, _, err := p.list(ctx); err != nil { // so that the page knows the number before the first pass
		p.logf("analytics: the reviews could not be listed: %v", err)
	}
	for d := p.first; p.sleep(ctx, d); d = p.every {
		p.tallyPass(ctx)
	}
}

// sleep reports whether to go on.
func (p *tallyPasser) sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
	return ctx.Err() == nil
}

// halted: GAOS stops, or the database is behind and must not get more work.
func (p *tallyPasser) halted(ctx context.Context) bool {
	if w, ok := p.st.(waitingReader); ok {
		if n, _, _ := w.Waiting(); n > 0 {
			return true
		}
	}
	return ctx.Err() != nil
}

// list answers the posted reviewer cards without a row, the newest first, as empty rows, and every row there is.
func (p *tallyPasser) list(ctx context.Context) (missing, rows []ReviewTally, err error) {
	if rows, err = p.st.ReviewTallies(ctx); err != nil {
		return nil, nil, err
	}
	have := make(map[string]bool, len(rows))
	for _, r := range rows {
		have[r.ID] = true
	}
	products, err := p.st.Products(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, pr := range products {
		cards, err := p.st.PRCards(ctx, pr.ID)
		if err != nil {
			return nil, nil, err
		}
		for _, t := range cards {
			owner, repo, n, ok := prKeyParts(t.DedupKey)
			if !ok || have[t.ID] || !isPRReviewerRole(t.Role) || !cardPosted(&t) {
				continue
			}
			r := tallyOf(t, owner+"/"+repo, n)
			r.At = lastRunEnd(ctx, p.st, t.ID)
			missing = append(missing, r)
		}
	}
	sort.SliceStable(missing, func(i, j int) bool { return missing[i].At > missing[j].At })
	p.missing.Store(int64(len(missing)))
	return missing, rows, nil
}

// tallyPass does the work once. It ends early when the database is in trouble; the next pass goes on.
func (p *tallyPasser) tallyPass(ctx context.Context) {
	p.tried, p.denied, p.refused, p.reads = map[string]bool{}, map[string]bool{}, map[string]bool{}, p.readsMax
	p.stored = map[string]map[string]string{}
	missing, rows, err := p.list(ctx)
	if err != nil {
		p.logf("analytics: the reviews could not be listed: %v", err)
		return
	}
	owed := map[string]bool{}
	for _, r := range missing {
		owed[r.ID] = true
	}
	var batch []ReviewTally
	flush := func() bool {
		if len(batch) == 0 {
			return true
		}
		if p.halted(ctx) {
			return false
		}
		_, err := p.st.SaveReviewTallies(ctx, batch)
		for _, r := range batch {
			if err != nil {
				p.strikes[r.ID]++
			} else {
				delete(owed, r.ID)
			}
		}
		if err != nil {
			p.logf("analytics: %d row(s) could not be saved: %v", len(batch), err)
		}
		batch = nil
		p.missing.Store(int64(len(owed)))
		return err == nil
	}
	add := func(r ReviewTally) bool {
		batch = append(batch, r)
		return len(batch) < tallyBatch || flush()
	}

	// The retention goes first, so that nothing below can hold it up.
	for _, r := range rows {
		if tallyExpired(r) && (r.Author != "" || !r.NoAuthor) {
			r.Author, r.NoAuthor = "", true
			if !add(r) {
				return
			}
		} else if r.Author != "" {
			p.authors[prRefKey(r.Repo, r.Number)] = tallyAuthor{login: r.Author}
		}
	}
	if !flush() {
		return
	}
	for _, r := range missing {
		if p.strikes[r.ID] >= tallyStrikes {
			continue
		}
		if !p.sleep(ctx, p.pause) || p.halted(ctx) {
			return
		}
		if err := p.read(ctx, &r); err != nil {
			p.strikes[r.ID]++
			p.logf("analytics: the review of %s could not be read: %v", r.ID, err)
			flush()
			return
		}
		if !add(r) {
			return
		}
	}
	if !flush() {
		return
	}
	for _, r := range rows {
		if len(r.Findings) == 0 || r.Author != "" || r.NoAuthor || tallyExpired(r) {
			continue
		}
		if p.halted(ctx) {
			return
		}
		if p.fillAuthor(ctx, &r); (r.Author != "" || r.NoAuthor) && !add(r) {
			return
		}
	}
	flush()
}

// tallyExpired: the row is too old to say who opened the pull request.
func tallyExpired(r ReviewTally) bool {
	return r.At < time.Unix(autoFixNow(), 0).AddDate(0, -tallyKeepMonths, 0).Unix()
}

// read fills r from the card's last attempt.
func (p *tallyPasser) read(ctx context.Context, r *ReviewTally) error {
	if r.At == 0 {
		r.Unread = true // without a time it belongs to no period, and would claim its violations before every other review
		return nil
	}
	conv, err := p.st.Conversation(ctx, r.ProductID, r.ID)
	if err != nil {
		return err
	}
	reply, prompt := "", ""
	if n := len(conv.Attempts); n > 0 {
		reply, prompt = conv.Attempts[n-1].Reply, conv.Attempts[n-1].Prompt
	}
	rv, err := parsePRReview(reply)
	r.Unread = err != nil || strings.TrimSpace(prompt) == ""
	r.Catalog = !r.Unread && strings.Contains(prompt, codingPolicyHeading)
	if r.Catalog {
		rv = postedReview(rv, prompt)
		body, known := stripMarkers(rv.Body), map[string]string{}
		for _, id := range citationsIn(body) {
			if policyNumberRe.MatchString(id) && strings.Contains(prompt, id) {
				known[id] = "" // what the catalog did not have was never posted (reviewPoints)
			}
		}
		r.Findings = tallyFindings(rv.Severity, body, known)
	}
	p.fillAuthor(ctx, r)
	return nil
}

// storedAuthor is the package's storedAuthor for a whole pass: a scan for every row would be quadratic.
func (p *tallyPasser) storedAuthor(ctx context.Context, r ReviewTally) string {
	byKey, ok := p.stored[r.ProductID]
	if !ok {
		prs, _ := p.st.PullRequests(ctx, r.ProductID)
		byKey = make(map[string]string, len(prs))
		for _, pr := range prs {
			byKey[pr.Key] = pr.Author
		}
		p.stored[r.ProductID] = byKey
	}
	return byKey[pullRequestKey(r.ProductID, r.Repo, r.Number)]
}

func (p *tallyPasser) fillAuthor(ctx context.Context, r *ReviewTally) {
	expired := tallyExpired(*r)
	if r.Author = p.storedAuthor(ctx, *r); r.Author == "" && !expired {
		a := p.ask(ctx, *r)
		r.Author, r.NoAuthor = a.login, a.gone
	}
	r.Auto = r.Auto || openedByGAOS(ctx, p.st, *r)
	if expired {
		r.Author, r.NoAuthor = "", true
	}
}

// ask reads the author from the forge, once per pull request and pass. The zero answer means: not known yet.
func (p *tallyPasser) ask(ctx context.Context, r ReviewTally) tallyAuthor {
	ref := prRefKey(r.Repo, r.Number)
	if a, ok := p.authors[ref]; ok {
		return a
	}
	owner, repo, ok := ghOwnerRepo(r.Repo)
	forge := forgeOf(owner, repo)
	if !ok || p.refused[forge] || p.reads <= 0 || p.tried[ref] || p.denied[strings.ToLower(r.Repo)] || !forgeHas(p.rd, r.Repo) || !p.sleep(ctx, p.pause) {
		return tallyAuthor{}
	}
	p.reads--
	p.tried[ref] = true
	pr, err := p.rd.pullRequest(ctx, owner, repo, r.Number)
	var ge *ghError
	a := tallyAuthor{}
	switch {
	case err == nil:
		a.login = afLineText(pr.User.Login, 60)
		a.gone = a.login == "" // a deleted account
	case errors.As(err, &ge) && (ge.Status == 404 || ge.Status == 410):
		a.gone = true
	case errors.As(err, &ge) && ge.Status == 403 && !ge.Limited:
		p.denied[strings.ToLower(r.Repo)] = true // this repository only: it must not hold up the others
		return a
	case errors.As(err, &ge) && (ge.Limited || ge.Status == 401 || ge.Status == 429):
		p.refused[forge] = true
		p.logf("analytics: the authors wait for the next pass: %v", err)
		return a
	default:
		return a
	}
	p.authors[ref] = a
	return a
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
