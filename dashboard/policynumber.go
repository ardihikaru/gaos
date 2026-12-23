package main

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The number of a proposed policy (D-157, docs/designs/policy-numbers.md): the series and the next free number
// come from policies/index.json of the repository that holds the policies. GAOS reads that file and writes nothing
// there. The file is another repository's text: every field is checked or cut before it is used.

const (
	policyIndexPath     = "policies/index.json"
	policyIndexBytes    = 1 << 20
	policyIndexEntries  = 900
	policyIndexFor      = time.Hour
	policyIndexPause    = time.Minute // after a failure, before a page tries again
	policyIndexTimeout  = 8 * time.Second
	policyIndexPageWait = 4 * time.Second
)

var (
	policyNumberRe  = regexp.MustCompile(`^(GO|FE|AT)-([1-9])([0-9]{2})$`)
	policyFileRe    = regexp.MustCompile(`^policies/([1-9])00-[a-z0-9-]+\.md$`)
	policyDocsRe    = regexp.MustCompile(`^[a-z0-9-]+(/[a-z0-9-]+)*\.html$`)
	policyOwnerRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
	policyRepoRe    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	policyCamelRe   = regexp.MustCompile(`([a-z])([A-Z])`)
	policyWordRe    = regexp.MustCompile(`[a-z][a-z0-9]{2,}`)
	errPolicyBad    = errors.New("the index has no usable policy")
	errPolicyNoRepo = errors.New("no repository is set")
	errPolicyNoGH   = errors.New("GitHub is not configured")
	errPolicySlow   = errors.New("the index was not read in time")
)

// policyEntry is one published policy of an index, retired ones included.
type policyEntry struct {
	ID, Title, Text string
	Scope           []string
}

// policySeries is a hundred of numbers.
type policySeries struct {
	ID, Name, File, DocsPath string
	Last                     int // the highest number ever listed, 1 to 99
}

// policyIndex is what one repository publishes. It is never changed after it was read.
type policyIndex struct {
	Kind, Repo string
	At         time.Time
	Series     []policySeries // by number
	Policies   map[string]policyEntry
	repoNames  map[string]bool // the first parts of the scopes that are plain names
}

func policySeriesOf(id string) string {
	if m := policyNumberRe.FindStringSubmatch(id); m != nil {
		return m[1] + "-" + m[2] + "00"
	}
	return ""
}

func (x *policyIndex) find(series string) *policySeries {
	for i := range x.Series {
		if x.Series[i].ID == series {
			return &x.Series[i]
		}
	}
	return nil
}

// nextNumber is the number after the highest of the series and after every held one above it. A gap below the
// highest is never offered: a retired policy may have been taken out of the index.
func (x *policyIndex) nextNumber(series string, held map[string]bool) (string, bool) {
	s := x.find(series)
	if s == nil {
		return "", false
	}
	for n := s.Last + 1; n <= 99; n++ {
		if id := fmt.Sprintf("%s%02d", strings.TrimSuffix(series, "00"), n); !held[id] {
			return id, true
		}
	}
	return "", false
}

// holdsNumber: an open or approved proposal keeps its number from the others.
func (p PolicyProposal) holdsNumber() bool {
	return p.DraftID != "" && (p.Status == proposalOpen || p.Status == proposalApproved)
}

// numbersHeld are the ids the proposals other than one hold.
func numbersHeld(all []PolicyProposal, except string) map[string]bool {
	held := map[string]bool{}
	for _, p := range all {
		if p.ID == except {
			continue
		}
		if p.holdsNumber() {
			held[p.DraftID] = true
		}
		if p.Status == proposalAdded && p.PolicyID != "" {
			held[p.PolicyID] = true
		}
	}
	return held
}

// parsePolicyIndex keeps the entries of the kind that hold up, and drops the rest.
func parsePolicyIndex(kind, repo string, raw []byte, now time.Time) (*policyIndex, error) {
	var in struct {
		Policies []struct {
			ID, Title, Summary string
			SeriesName         string `json:"series_name"`
			ExpectedFix        string `json:"expected_fix"`
			SourceFile         string `json:"source_file"`
			DocsPath           string `json:"docs_path"`
			Scope              []string
		}
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, errPolicyBad
	}
	x := &policyIndex{Kind: kind, Repo: repo, At: now, Policies: map[string]policyEntry{}, repoNames: map[string]bool{}}
	want, series := policyIDPrefix(kind), map[string]*policySeries{}
	for i, e := range in.Policies {
		m := policyNumberRe.FindStringSubmatch(e.ID)
		if i >= policyIndexEntries || m == nil || m[1] != want || m[3] == "00" {
			continue
		}
		if _, twice := x.Policies[e.ID]; twice {
			continue
		}
		n, _ := strconv.Atoi(m[3])
		id := policySeriesOf(e.ID)
		s := series[id]
		if s == nil {
			s = &policySeries{ID: id}
			series[id] = s
		}
		s.Last = max(s.Last, n)
		if s.Name == "" {
			s.Name = policyLineText(e.SeriesName, gapTitleMax)
		}
		if f := policyFileRe.FindStringSubmatch(e.SourceFile); s.File == "" && f != nil && f[1] == m[2] {
			s.File = e.SourceFile
		}
		if s.DocsPath == "" && len(e.DocsPath) <= 200 && policyDocsRe.MatchString(e.DocsPath) {
			s.DocsPath = e.DocsPath
		}
		for _, sc := range e.Scope {
			if first, _, ok := strings.Cut(sc, "/"); ok && policyRepoRe.MatchString(first) && strings.Trim(first, ".") != "" {
				x.repoNames[first] = true
			}
		}
		x.Policies[e.ID] = policyEntry{ID: e.ID, Title: policyLineText(e.Title, gapTitleMax), Scope: e.Scope[:min(len(e.Scope), 50)],
			Text: e.Title + " " + clipText(e.Summary, 1000) + " " + clipText(e.ExpectedFix, 400)}
	}
	if len(x.Policies) == 0 {
		return nil, errPolicyBad
	}
	for _, s := range series {
		x.Series = append(x.Series, *s)
	}
	slices.SortFunc(x.Series, func(a, b policySeries) int { return cmp.Compare(a.ID, b.ID) })
	return x, nil
}

// ---- the recommended series (§3.4) ----

func policyWords(s string) []string {
	return policyWordRe.FindAllString(strings.ToLower(policyCamelRe.ReplaceAllString(s, "$1 $2")), -1)
}

// policyFolders are a path's leading plain folders.
func policyFolders(path string, dropFirst bool) []string {
	parts := strings.Split(strings.Trim(path, "` "), "/")
	if dropFirst && len(parts) > 1 {
		parts = parts[1:]
	}
	for i, p := range parts {
		if strings.ContainsAny(p, "*{.") {
			return parts[:i]
		}
	}
	return parts
}

func sameStart(a, b []string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] && a[n] != "" {
		n++
	}
	return n
}

// splitScope splits a list of path patterns at the commas outside braces.
func splitScope(s string) []string {
	var out []string
	depth, start := 0, 0
	add := func(one string) {
		if one = strings.Join(strings.Fields(strings.ReplaceAll(one, "`", "")), " "); one != "" {
			out = append(out, one)
		}
	}
	for i, r := range s {
		switch {
		case r == '{':
			depth++
		case r == '}' && depth > 0:
			depth--
		case r == ',' && depth == 0:
			add(s[start:i])
			start = i + 1
		}
	}
	add(s[start:])
	return out
}

// startsWithRepo: the path's first part names a repository, not a folder.
func startsWithRepo(path string, p PolicyProposal, x *policyIndex) bool {
	first, _, ok := strings.Cut(path, "/")
	if !ok {
		return false
	}
	if x != nil && x.repoNames[first] {
		return true
	}
	for _, o := range p.Occurrences {
		if _, repo, _ := strings.Cut(o.Repo, "/"); repo != "" && repo == first {
			return true
		}
	}
	return false
}

// rank orders the series by how well the proposal fits them, the best first, and names the closest policy of the
// best one. ok is false when nothing in the proposal matches any series.
func (x *policyIndex) rank(p PolicyProposal) (series []string, closest policyEntry, ok bool) {
	type doc struct {
		tf    map[string]int
		n     int
		folds []int
	}
	docs, df := map[string]*doc{}, map[string]int{}
	put := func(d *doc, w string) {
		if d.tf[w] == 0 {
			df[w]++
		}
		d.tf[w]++
		d.n++
	}
	for _, s := range x.Series {
		d := &doc{tf: map[string]int{}}
		docs[s.ID] = d
		for _, w := range policyWords(s.Name) {
			for range 6 {
				put(d, w)
			}
		}
	}
	var paths [][]string
	for _, one := range splitScope(p.Scope) {
		paths = append(paths, policyFolders(one, startsWithRepo(one, p, x)))
	}
	for _, o := range p.Occurrences {
		paths = append(paths, policyFolders(o.Path, false))
	}
	words := map[string][]string{}
	for id, e := range x.Policies {
		d := docs[policySeriesOf(id)]
		ws := policyWords(e.Text)
		slices.Sort(ws)
		ws = slices.Compact(ws)
		words[id] = ws
		for _, w := range ws {
			put(d, w)
		}
		best := 0
		for _, sc := range e.Scope {
			f := policyFolders(sc, true)
			for _, q := range paths {
				best = max(best, sameStart(f, q))
			}
		}
		d.folds = append(d.folds, best)
	}
	count := map[string]int{}
	for _, w := range policyWords(p.Title + " " + p.Title + " " + p.Rule + " " + p.Label) {
		count[w]++
	}
	query := make([]string, 0, len(count))
	for w := range count {
		query = append(query, w)
	}
	slices.Sort(query) // floats are added in one order, so that equal scores stay equal
	weight := func(w string) float64 { return 1 + math.Log(float64(count[w])) }
	rarity := func(w string) float64 { return math.Log(float64(len(x.Series)+1) / float64(df[w])) }
	total := 0.0
	for _, w := range query {
		total += weight(w)
	}
	score := map[string]float64{}
	for id, d := range docs {
		text := 0.0
		for _, w := range query {
			if d.tf[w] > 0 {
				text += weight(w) * rarity(w) * math.Log(1+300*float64(d.tf[w])/float64(d.n))
			}
		}
		if total > 0 {
			text /= total
		}
		slices.SortFunc(d.folds, func(a, b int) int { return b - a })
		sum, n := 0, min(3, len(d.folds))
		for _, f := range d.folds[:n] {
			sum += f
		}
		score[id] = text + 0.25*float64(sum)/float64(max(n, 1))
		series = append(series, id)
	}
	slices.SortFunc(series, func(a, b string) int {
		return cmp.Or(cmp.Compare(score[b], score[a]), cmp.Compare(a, b))
	})
	if score[series[0]] <= 0 {
		slices.Sort(series)
		return series, policyEntry{}, false
	}
	top := 0.0
	for id, e := range x.Policies {
		if policySeriesOf(id) != series[0] {
			continue
		}
		v := 0.0
		for _, w := range query {
			if _, has := slices.BinarySearch(words[id], w); has {
				v += weight(w) * rarity(w)
			}
		}
		if v /= math.Sqrt(float64(len(words[id]) + 1)); v > top || (v == top && v > 0 && id < closest.ID) {
			top, closest = v, e
		}
	}
	return series, closest, true
}

// ---- reading the index (§3.2) ----

type policyIndexReader interface {
	policyIndexFile(ctx context.Context, owner, repo string) ([]byte, error)
}

// policyIndexFile reads the index of the default branch. fileAt stops at 64 KiB, and an index is larger.
func (c *ghClient) policyIndexFile(ctx context.Context, owner, repo string) ([]byte, error) {
	b, err := c.doUpTo(ctx, http.MethodGet, fmt.Sprintf("%s/repos/%s/%s/contents/%s", c.base, url.PathEscape(owner), url.PathEscape(repo), policyIndexPath),
		nil, 2*policyIndexBytes)
	if err != nil {
		return nil, err
	}
	var r struct{ Type, Encoding, Content string }
	if json.Unmarshal(b, &r) != nil || r.Type != "file" || r.Encoding != "base64" {
		return nil, errPolicyBad
	}
	raw, err := base64.StdEncoding.DecodeString(strings.NewReplacer("\n", "", "\r", "").Replace(r.Content))
	if err != nil || len(raw) > policyIndexBytes {
		return nil, errPolicyBad
	}
	return raw, nil
}

type policyIndexState struct {
	idx      *policyIndex
	err      error // of the last read; nil after a good one
	failedAt time.Time
	flight   chan struct{} // closed when the running read ends
}

// policyNumbers keeps the index of each kind. A nil one knows no repository.
type policyNumbers struct {
	gh    policyIndexReader // nil: GitHub is not configured
	repos map[string]string // kind to owner/repo
	now   func() time.Time
	mu    sync.Mutex
	state map[string]*policyIndexState
}

func newPolicyNumbers(gh policyIndexReader, repos map[string]string) *policyNumbers {
	return &policyNumbers{gh: gh, repos: repos, now: time.Now, state: map[string]*policyIndexState{}}
}

// policyReposFromEnv reads GAOS_POLICY_REPOS, a comma list of kind=owner/repo.
func policyReposFromEnv(logf func(string, ...any)) map[string]string {
	repos := map[string]string{}
	put := func(kind, ref string) bool {
		owner, repo, ok := strings.Cut(strings.TrimSpace(ref), "/")
		if !ok || !policyOwnerRe.MatchString(owner) || !policyRepoRe.MatchString(repo) || repo == "." || repo == ".." {
			return false
		}
		repos[kind] = owner + "/" + repo
		return true
	}
	for _, one := range strings.Split(os.Getenv("GAOS_POLICY_REPOS"), ",") {
		if one = strings.TrimSpace(one); one == "" {
			continue
		}
		kind, ref, _ := strings.Cut(one, "=")
		switch kind = strings.TrimSpace(kind); kind {
		case policyKindBE, policyKindFE, policyKindAuto:
			if !put(kind, ref) {
				logf("policy numbers: the %s entry of GAOS_POLICY_REPOS is not owner/repo; ignored", kind)
			}
		default:
			logf("policy numbers: an entry of GAOS_POLICY_REPOS has an unknown kind; ignored")
		}
	}
	if ref := strings.TrimSpace(os.Getenv("GAOS_POLICY_SYNC_GITHUB_REPO")); repos[policyKindBE] == "" && ref != "" {
		put(policyKindBE, ref)
	}
	return repos
}

func (n *policyNumbers) repo(kind string) string {
	if n == nil {
		return ""
	}
	return n.repos[kind]
}

// index is the kind's index. fresh reads it now; otherwise a kept one serves for an hour, and a failure is not
// repeated for a minute. With an error, the index is the last good one, or nil.
func (n *policyNumbers) index(ctx context.Context, kind string, fresh bool, wait time.Duration) (*policyIndex, error) {
	repo := n.repo(kind)
	if repo == "" {
		return nil, errPolicyNoRepo
	}
	if n.gh == nil {
		return nil, errPolicyNoGH
	}
	n.mu.Lock()
	st := n.state[kind]
	if st == nil {
		st = &policyIndexState{}
		n.state[kind] = st
	}
	if !fresh {
		if st.err == nil && st.idx != nil && n.now().Sub(st.idx.At) < policyIndexFor {
			defer n.mu.Unlock()
			return st.idx, nil
		}
		if st.err != nil && n.now().Sub(st.failedAt) < policyIndexPause {
			defer n.mu.Unlock()
			return st.idx, st.err
		}
	}
	if st.flight == nil {
		st.flight = make(chan struct{})
		go n.read(st, kind, repo)
	}
	flight, last := st.flight, st.idx
	n.mu.Unlock()

	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-flight:
		n.mu.Lock()
		defer n.mu.Unlock()
		return st.idx, st.err
	case <-t.C:
		return last, errPolicySlow
	case <-ctx.Done():
		return last, errPolicySlow
	}
}

// read is one shared read. It does not end with the request that began it.
func (n *policyNumbers) read(st *policyIndexState, kind, repo string) {
	ctx, cancel := context.WithTimeout(context.Background(), policyIndexTimeout)
	defer cancel()
	owner, name, _ := strings.Cut(repo, "/")
	raw, err := n.gh.policyIndexFile(ctx, owner, name)
	var idx *policyIndex
	if err == nil {
		idx, err = parsePolicyIndex(kind, repo, raw, n.now())
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if st.err = err; err == nil {
		st.idx = idx
	} else {
		st.failedAt = n.now()
	}
	close(st.flight)
	st.flight = nil
}

// policyIndexProblem says in plain words why the numbers of a kind are missing.
func policyIndexProblem(err error, kind, repo string) string {
	var ge *ghError
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errPolicyNoRepo):
		return "GAOS does not know the repository of the " + strings.ToLower(proposalKindLabel(kind)) + " policies. Set GAOS_POLICY_REPOS."
	case errors.Is(err, errPolicyNoGH):
		return "GitHub is not configured, so GAOS cannot read " + repo + "."
	case errors.Is(err, errPolicyBad):
		return repo + " has no usable " + policyIndexPath + "."
	case errors.As(err, &ge) && !ge.Limited && (ge.Status == 401 || ge.Status == 403 || ge.Status == 404):
		return "The GitHub review account cannot read " + policyIndexPath + " in " + repo + "."
	}
	return "GitHub could not be read. Try again in a minute."
}

// samePolicyTitle compares a proposal's title with a published one, which may hold the draft's escapes.
func samePolicyTitle(proposal, published string) bool {
	return sameProposalTitle(proposal, published) || sameProposalTitle(proposal, html.UnescapeString(published))
}
