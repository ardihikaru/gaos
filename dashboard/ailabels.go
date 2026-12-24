package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// The labels that mark AI work (D-158, docs/designs/re-review-labels.md) and size (D-168) on GitHub. The list is closed: no
// other label name of a pull request is stored, logged or shown.

const (
	LabelAIInitialReview    = "ai-initial-review"
	LabelReReview1          = "#1-re-review"
	LabelReReview2          = "#2-re-review"
	LabelAIUnitTestWorker   = "ai-unit-test-worker"
	LabelAIAutomationWorker = "ai-automation-worker"
	LabelBigPR              = "big-pull-request"
	LabelHugePR             = "huge-pull-request"
)

// aiLabel is one label: what it is called and looks like on GitHub, and what the legend says of it.
type aiLabel struct {
	Name, Group, Color, Text string
	Developer                bool // a developer adds it; GAOS adds every other
}

var aiLabels = []aiLabel{
	{Name: LabelAIAssisted, Group: "Written by AI", Color: "ededed", Text: "An AI wrote this change"},
	{Name: LabelAIUnitTestWorker, Group: "AI worker", Color: "0e8a16", Text: "An AI unit-test worker opened this pull request"},
	{Name: LabelAIAutomationWorker, Group: "AI worker", Color: "5319e7", Text: "An AI automation worker opened this pull request"},
	{Name: LabelAIInitialReview, Group: "AI review round", Color: "1d76db", Text: "GAOS planned the first AI review"},
	{Name: LabelReReview1, Group: "AI review round", Color: "fbca04", Text: "Asks for the 2nd AI review, after a fix", Developer: true},
	{Name: LabelReReview2, Group: "AI review round", Color: "d93f0b", Text: "Asks for the 3rd and last AI review, after a fix", Developer: true},
	{Name: LabelBigPR, Group: "Pull request size", Color: "fef2c0", Text: "Over 400 changed lines or 15 files: say why in the description"},
	{Name: LabelHugePR, Group: "Pull request size", Color: "b60205", Text: "Over 1000 changed lines or 30 files: split it. Not reviewed by AI"},
}

// reReviewLabels ask for the review after round k: the first for round 2, the second for round 3.
var reReviewLabels = []string{LabelReReview1, LabelReReview2}

func aiLabelOf(name string) (aiLabel, bool) {
	for _, l := range aiLabels {
		if strings.EqualFold(l.Name, name) {
			return l, true
		}
	}
	return aiLabel{}, false
}

// aiLabelNames keeps the names of the list, in the list's order and spelling.
func aiLabelNames(names ...string) []string {
	var out []string
	for _, l := range aiLabels {
		if containsFold(names, l.Name) {
			out = append(out, l.Name)
		}
	}
	return out
}

func prAILabels(pr ghPR) []string {
	names := make([]string, 0, len(pr.Labels))
	for _, l := range pr.Labels {
		names = append(names, l.Name)
	}
	return aiLabelNames(names...)
}

// ---------------------------------------------------------------- GitHub

func (c *ghClient) postJSON(ctx context.Context, u string, in any) error {
	return c.sendJSON(ctx, http.MethodPost, u, in)
}

func (c *ghClient) sendJSON(ctx context.Context, method, u string, in any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	_, err = c.do(ctx, method, u, b)
	return err
}

// ensureLabel creates a repository's label when it is missing. One that exists is left as it is.
func (c *ghClient) ensureLabel(ctx context.Context, owner, repo, name string) error {
	base := fmt.Sprintf("%s/repos/%s/%s/labels", c.base, url.PathEscape(owner), url.PathEscape(repo))
	var probe struct{}
	err := c.get(ctx, base+"/"+url.PathEscape(name), &probe)
	var ge *ghError
	if !errors.As(err, &ge) || ge.Status != 404 {
		return err
	}
	body := map[string]string{"name": name, "color": "ededed"}
	if l, ok := aiLabelOf(name); ok {
		body["color"], body["description"] = l.Color, l.Text
	}
	err = c.postJSON(ctx, base, body)
	if errors.As(err, &ge) && ge.Status == 422 {
		return nil // created meanwhile
	}
	return err
}

// addAILabels puts labels of the list on a pull request with the review token. It takes only the names GAOS
// itself adds, so GAOS can never ask itself for a review. The first write to a repository also creates those
// of the list that are missing there.
func (c *ghClient) addAILabels(ctx context.Context, owner, repo string, n int, names []string) error {
	for _, name := range names {
		if l, ok := aiLabelOf(name); !ok || l.Developer {
			return fmt.Errorf("refused label %q", name)
		}
	}
	key := strings.ToLower(owner + "/" + repo)
	if _, done := c.labelled.Load(key); !done {
		for _, l := range aiLabels {
			if err := c.ensureLabel(ctx, owner, repo, l.Name); err != nil {
				return err
			}
		}
		c.labelled.Store(key, true)
	}
	return c.postJSON(ctx, fmt.Sprintf("%s/repos/%s/%s/issues/%d/labels", c.base, url.PathEscape(owner), url.PathEscape(repo), n),
		map[string]any{"labels": names})
}

func (f *forges) addAILabels(ctx context.Context, owner, repo string, n int, names []string) error {
	c, err := f.rc(owner, repo)
	if err != nil {
		return err
	}
	return c.addAILabels(ctx, owner, repo, n, names)
}

// ---------------------------------------------------------------- the writer GAOS shares

const (
	aiLabelTimeout = 10 * time.Second
	aiLabelPause   = time.Hour
)

type aiLabelPoster interface {
	addAILabels(ctx context.Context, owner, repo string, n int, names []string) error
	removeSizeLabel(ctx context.Context, owner, repo string, n int, name string) error
}

// aiLabeler writes labels as a side effect that may fail: a failure is logged once per repository and class,
// and the repository is left alone for an hour. A nil one writes nothing.
type aiLabeler struct {
	st   Store
	gh   aiLabelPoster
	now  func() time.Time
	logf func(string, ...any)

	mu     sync.Mutex
	paused map[string]time.Time
	told   map[string]bool
}

func newAILabeler(st Store, gh aiLabelPoster, logf func(string, ...any)) *aiLabeler {
	return &aiLabeler{st: st, gh: gh, now: time.Now, logf: logf, paused: map[string]time.Time{}, told: map[string]bool{}}
}

func (l *aiLabeler) add(ctx context.Context, productID, owner, repo string, n int, names ...string) {
	if len(names) == 0 || !l.write(ctx, owner, repo, func(ctx context.Context) error { return l.gh.addAILabels(ctx, owner, repo, n, names) }) {
		return
	}
	if _, err := l.st.NoteAddedLabels(ctx, productID, pullRequestKey(productID, owner+"/"+repo, n), names); err != nil && !errors.Is(err, ErrNotFound) {
		l.logf("labels: %s#%d could not be recorded: %s", strings.ToLower(owner+"/"+repo), n, errClass(err))
	}
}

// write makes one write to a repository's labels and reports whether it was made.
func (l *aiLabeler) write(ctx context.Context, owner, repo string, do func(context.Context) error) bool {
	if l == nil || l.gh == nil || forgeOf(owner, repo) != forgeGitHub {
		return false
	}
	entry := strings.ToLower(owner + "/" + repo)
	l.mu.Lock()
	wait := l.now().Before(l.paused[entry])
	l.mu.Unlock()
	if wait {
		return false
	}
	wctx, cancel := context.WithTimeout(ctx, aiLabelTimeout)
	err := do(wctx)
	cancel()
	if errors.Is(err, errNoForge) {
		return false
	}
	if err != nil {
		class := ghErrorClass(err)
		l.mu.Lock()
		l.paused[entry] = l.now().Add(aiLabelPause)
		first := !l.told[entry+" "+class]
		l.told[entry+" "+class] = true
		l.mu.Unlock()
		if first {
			l.logf("labels: %s: a label could not be written: %s; reviews go on", entry, class)
		}
		return false
	}
	return true
}

// repair adds what a pull request of this row should have and never had.
func (l *aiLabeler) repair(ctx context.Context, r PullRequest) {
	owner, repo, ok := ghOwnerRepo(r.Repo)
	if l == nil || !ok || r.State != PRStateOpen {
		return
	}
	want := LabelAIAutomationWorker
	if r.Kind == PRKindReview {
		want = LabelAIInitialReview
	}
	if containsFold(r.LabelsSeen, want) {
		return
	}
	if r.Kind == PRKindReview {
		cards, err := l.st.PRCards(ctx, r.ProductID)
		if err != nil {
			return
		}
		found := false
		for i := range cards {
			c := &cards[i]
			round, _ := reviewRound(c)
			found = found || (round == 1 && c.Status != StatusCanceled && prCardRef(c) == prRefKey(r.Repo, r.Number))
		}
		if !found {
			return
		}
	}
	l.add(ctx, r.ProductID, owner, repo, r.Number, want)
}

// ---------------------------------------------------------------- the row

// NoteAddedLabels records labels GAOS just put on a pull request. It touches nothing else of the row.
func (s *MemStore) NoteAddedLabels(ctx context.Context, productID, key string, names []string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.pullRequests[key]
	if !ok || cur.ProductID != productID {
		return Result{}, ErrNotFound
	}
	labels, seen := aiLabelNames(slices.Concat(names, cur.Labels)...), aiLabelNames(slices.Concat(names, cur.LabelsSeen)...)
	if len(labels) == len(cur.Labels) && len(seen) == len(cur.LabelsSeen) {
		return Result{}, nil
	}
	cur.Labels, cur.LabelsSeen = labels, seen
	s.pullRequests[key] = cur
	return Result{PullRequests: []PullRequest{cur}}, nil
}

func (s *ArcadeStore) NoteAddedLabels(ctx context.Context, productID, key string, names []string) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.NoteAddedLabels(ctx, productID, key, names) })
}

func (readOnly) NoteAddedLabels(context.Context, string, string, []string) (Result, error) {
	return Result{}, reject(replayRefusal)
}
