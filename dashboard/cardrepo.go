package main

// The card repository and the verified state of a linked repository (D-139,
// docs/designs/card-repository.md).
//
// A card's repository is derived when the board is read, never stored (§2.1): the working
// repository is where the card's change lands, the subject repository is what it is about.
// A linked repository's last check is stored on the product (§2.3).

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"
)

// RepoCheck is what the last check of one linked repository found. Stored on the product,
// keyed by the lower-cased entry (Master.RepoChecks).
type RepoCheck struct {
	Read  bool   `json:"read"`
	Write string `json:"write"`          // checkWriteYes | checkWriteNo | checkWriteNone | checkWriteUnknown
	Note  string `json:"note,omitempty"` // the text the check answered, clipped
	At    int64  `json:"at"`             // unix seconds
	By    string `json:"by"`             // set by the store to the actor's alias, never the email
}

const (
	checkWriteYes     = "yes"
	checkWriteNo      = "no"
	checkWriteNone    = "none"    // no write token for that forge
	checkWriteUnknown = "unknown" // not confirmed
	checkNoteMax      = 200
)

// healthy is a check that read the repository and confirmed what can be confirmed of its write
// access: nothing to flag.
func (c RepoCheck) healthy() bool { return c.Read && c.Write != checkWriteUnknown }

// SetRepoCheck records one check (D-139 §2.3). It always returns the master: the Arcade store
// writes the product only when the Result carries it, and a repeat check still moves At.
func (s *MemStore) SetRepoCheck(ctx context.Context, productID, entry string, c RepoCheck, actor string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.masterPtr(productID)
	if m == nil {
		return Result{}, ErrNotFound
	}
	i := indexFold(m.Repos, cleanEntry(entry))
	if i < 0 {
		return Result{}, repoRefusal{http.StatusNotFound, "Not linked: " + cleanEntry(entry) + "."}
	}
	stored := strings.TrimSpace(m.Repos[i])
	key := strings.ToLower(stored)
	alias := actorAlias(actor)
	c.By = alias
	c.Note = clipRunes(c.Note, checkNoteMax)
	prev, had := m.RepoChecks[key]
	changed := (had && (prev.Read != c.Read || prev.Write != c.Write)) || (!had && !c.healthy())
	if m.RepoChecks == nil {
		m.RepoChecks = map[string]RepoCheck{}
	}
	m.RepoChecks[key] = c
	text := s.productName(productID) + ": " + stored + " checked by " + alias + ": " + checkWords(c)
	if changed {
		text += ", changed"
	}
	ev := s.emit(RecordUpdated, productID, text, KindInfo, EventPayload{Actor: alias, Rule: "repo-check"})
	cl := m.Clone()
	return Result{Master: &cl, NewEvents: []Event{ev}, Toast: "Checked " + stored + ": " + checkWords(c) + "."}, nil
}

// checkWords is a check as the event and the toast say it.
func checkWords(c RepoCheck) string {
	if !c.Read {
		return "cannot read"
	}
	switch c.Write {
	case checkWriteYes:
		return "readable and writable"
	case checkWriteNo:
		return "readable, read-only"
	case checkWriteNone:
		return "readable, no write token"
	}
	return "readable, write unconfirmed"
}

// RepoCheckView is one row's verified state as the Repositories block prints it (§2.5).
type RepoCheckView struct {
	Chip, Tone, AgeText, DateTime, By string
	Stale                             bool
}

// repoCheckStale is how old a check may be before the block says so.
const repoCheckStale = 7 * 24 * time.Hour

// repoCheckView builds the view of an entry's check; now is the caller's clock, so a template
// never reads one.
func repoCheckView(c RepoCheck, ok bool, now time.Time) RepoCheckView {
	if !ok {
		return RepoCheckView{Chip: "Not checked yet", Tone: "quiet-dashed"}
	}
	v := RepoCheckView{By: c.By, DateTime: pageTime(c.At)}
	switch {
	case !c.Read:
		v.Chip, v.Tone = "Cannot read", "alarm"
	case c.Write == checkWriteYes:
		v.Chip, v.Tone = "Readable · writable", "quiet"
	case c.Write == checkWriteNo:
		v.Chip, v.Tone = "Readable · read-only", "quiet"
	case c.Write == checkWriteNone:
		v.Chip, v.Tone = "Readable · no write token", "quiet"
	default:
		v.Chip, v.Tone = "Readable · write unconfirmed", "warm"
	}
	age := now.Sub(time.Unix(c.At, 0))
	v.Stale = age > repoCheckStale
	v.AgeText = "checked " + ageWords(age) + " ago"
	if c.By != "" {
		v.AgeText += " by " + c.By
	}
	return v
}

// ageWords is a duration as "just now"-free short text: "5 min", "3 h", "3 d".
func ageWords(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "under a minute"
	case d < time.Hour:
		return itoa(int(d/time.Minute)) + " min"
	case d < 48*time.Hour:
		return itoa(int(d/time.Hour)) + " h"
	}
	return itoa(int(d/(24*time.Hour))) + " d"
}

// ---------------------------------------------------------------- the card's repository (§2.1, §2.2)

// CardRepo is a card's repository as the board shows it. Derived at read time, never stored.
type CardRepo struct {
	Branch     string         `json:"branch,omitempty"`
	Commit     string         `json:"commit,omitempty"`
	IssueURL   string         `json:"issueURL,omitempty"`
	ReceiptURL string         `json:"receiptURL,omitempty"`
	PullURL    string         `json:"pullURL,omitempty"` // the pull request of a repository card (D-155)
	PullText   string         `json:"pullText,omitempty"`
	Name       string         `json:"name"`            // working repository: where the change lands; "" when none
	About      string         `json:"about,omitempty"` // subject repository, when it differs from Name
	Kind       string         `json:"kind,omitempty"`  // "be" | "fe" | "fullstack" | ""
	State      string         `json:"state"`           // "linked" | "unlinked" | "none"
	Source     string         `json:"source,omitempty"`
	Repos      []string       `json:"repos,omitempty"` // related repositories, at most cardRelatedMax
	Tasks      []CardRepoTask `json:"tasks,omitempty"` // related tasks, at most cardRelatedMax
	MoreRepos  int            `json:"moreRepos,omitempty"`
	MoreTasks  int            `json:"moreTasks,omitempty"`
}

// CardRepoTask is a related task in a card's popover. CardRef is another type (conversation.go).
type CardRepoTask struct {
	ID     string `json:"id"` // only an id that matches cardIDPattern is sent
	Title  string `json:"title"`
	Status string `json:"status"`
}

const (
	cardRelatedMax = 5   // Miller: at most this many related tasks and related repositories
	cardRepoMax    = 200 // a displayed repository name is clipped to this many runes
	cardStatePlain = "linked"
	cardStateGone  = "unlinked"
	cardStateNone  = "none"
)

// cardWork is what one card's key says: the repository its change lands in, the one it is about,
// where that came from, and the subject that joins it to related cards.
type cardWork struct{ name, about, source, subject string }

// cardIndex is built once per request, under the store's read lock (§2.2).
type cardIndex struct {
	m         *Master
	productID string
	defects   map[string]*Defect
	auto      string                   // the automation repository, validated; "" when none
	bySubject map[string][]*TaskRecord // subject → the product's cards
	prByRef   map[string]PullRequest   // lower-cased owner/repo#n → this product's row
	byBundle  map[string][]PullRequest // lower-cased bundle key → this product's rows
	memo      map[string]cardWork      // task id → derived
	// tasksOf answers "the product's cards of this subject". The full index reads bySubject; the
	// single-card path first records which subjects related() asks for, then scans once for them.
	tasksOf func(subject string) []*TaskRecord
	// prRow and bundleRows answer the same two questions for the pull-request rows: the full index
	// reads prByRef and byBundle, the single-card path scans the rows and keeps no map of them.
	canons     map[string]string                    // raw name → canon: a product names a few repositories, thousands of times
	prRow      func(ref string) (PullRequest, bool) // ref is lower-cased owner/repo#n
	bundleRows func(bundle string) []PullRequest    // bundle is a lower-cased bundle key
}

// buildCardIndex indexes a product's cards and pull-request rows. tasks nil means "every card of
// the product". Caller holds s.mu.
func (s *MemStore) buildCardIndex(m *Master, productID string, tasks []*TaskRecord) *cardIndex {
	ix := s.newCardIndex(m, productID)
	s.indexRows(ix)
	ix.tasksOf = func(k string) []*TaskRecord { return ix.bySubject[k] }
	if tasks == nil {
		for i := range s.tasks {
			if s.tasks[i].DeskID == productID {
				tasks = append(tasks, &s.tasks[i])
			}
		}
	}
	for _, t := range tasks {
		if w := ix.work(t); w.subject != "" {
			ix.bySubject[w.subject] = append(ix.bySubject[w.subject], t)
		}
	}
	return ix
}

// newCardIndex is the part every path needs: the automation repository. Caller holds s.mu.
func (s *MemStore) newCardIndex(m *Master, productID string) *cardIndex {
	ix := &cardIndex{m: m, productID: productID, defects: s.defects,
		bySubject: map[string][]*TaskRecord{}, memo: map[string]cardWork{}}
	if len(m.AutoFix.AutomationRepos) > 0 {
		ix.auto = ix.canon(m.AutoFix.AutomationRepos[0])
	}
	return ix
}

// indexRows is the full index's pull-request rows: two maps, built in one pass.
func (s *MemStore) indexRows(ix *cardIndex) {
	ix.prByRef, ix.byBundle = map[string]PullRequest{}, map[string][]PullRequest{}
	for _, r := range s.pullRequests {
		if r.ProductID != ix.productID {
			continue
		}
		ix.prByRef[strings.ToLower(r.Repo)+"#"+itoa(r.Number)] = r
		if r.BundleKey != "" {
			k := strings.ToLower(r.BundleKey)
			ix.byBundle[k] = append(ix.byBundle[k], r)
		}
	}
	ix.prRow = func(ref string) (PullRequest, bool) { r, ok := ix.prByRef[ref]; return r, ok }
	ix.bundleRows = func(k string) []PullRequest { return ix.byBundle[k] }
}

// buildCardIndexFor is the index of ONE card (BoardCard, D-095): not every card of the product, only
// the ones that share a subject with this card. It must stay as cheap as the scan that found the
// card, so it derives no card it does not keep and builds no map per card.
//
// It reuses related() twice rather than restating its traversal: the first pass answers every
// tasksOf with nothing and records the subjects asked for (they come from the pull-request rows and
// the defect, never from a task); one scan then keeps the cards of those subjects; the second pass,
// run by cardRepo, reads them. A card of any other subject cannot reach the result.
func (s *MemStore) buildCardIndexFor(m *Master, productID string, t *TaskRecord) *cardIndex {
	ix := s.newCardIndex(m, productID)
	ix.prRow = func(ref string) (PullRequest, bool) {
		h := strings.LastIndex(ref, "#")
		if h <= 0 {
			return PullRequest{}, false
		}
		for _, r := range s.pullRequests {
			if r.ProductID == productID && strings.EqualFold(r.Repo, ref[:h]) && itoa(r.Number) == ref[h+1:] {
				return r, true
			}
		}
		return PullRequest{}, false
	}
	ix.bundleRows = func(k string) (rows []PullRequest) {
		for _, r := range s.pullRequests {
			if r.ProductID == productID && r.BundleKey != "" && strings.EqualFold(r.BundleKey, k) {
				rows = append(rows, r)
			}
		}
		return rows
	}
	wanted := map[string]bool{}
	ix.tasksOf = func(k string) []*TaskRecord { wanted[k] = true; return nil }
	ix.related(t, ix.work(t))
	if len(wanted) > 0 {
		for i := range s.tasks {
			x := &s.tasks[i]
			if x.DeskID != productID || x.ID == t.ID {
				continue
			}
			// derive, not work: a card that is not kept is not memoized.
			if sub := ix.derive(x).subject; sub != "" && wanted[sub] {
				ix.bySubject[sub] = append(ix.bySubject[sub], x)
			}
		}
	}
	ix.tasksOf = func(k string) []*TaskRecord { return ix.bySubject[k] }
	return ix
}

// canon is a repository name made safe to show and compare: it must parse, holds no
// bidirectional control, is clipped, and takes the stored spelling when the product links it. "" when it is
// not a repository (the card then shows none, never a guess).
func (ix *cardIndex) canon(raw string) string {
	if c, ok := ix.canons[raw]; ok {
		return c
	}
	c := ix.canonOf(raw)
	if ix.canons == nil {
		ix.canons = map[string]string{}
	}
	ix.canons[raw] = c
	return c
}

func (ix *cardIndex) canonOf(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	// A name with a bidirectional control is dropped, not cleaned: cleaned, it could read as a
	// repository the product links, and give hostile text a "linked" state.
	if stripBidi(raw) != raw {
		return ""
	}
	raw = clipRunes(raw, cardRepoMax)
	if _, ok := parseRepo(raw); !ok {
		return ""
	}
	if i := indexFold(ix.m.Repos, raw); i >= 0 {
		return strings.TrimSpace(ix.m.Repos[i])
	}
	return strings.ToLower(raw)
}

// work is the memoized derivation for one card.
func (ix *cardIndex) work(t *TaskRecord) cardWork {
	if w, ok := ix.memo[t.ID]; ok {
		return w
	}
	w := ix.derive(t)
	ix.memo[t.ID] = w
	return w
}

// derive reads a card's key by its FULL structure; a row that does not match falls through to the
// next, so a pull request of a repository whose owner is named like a key prefix is still one.
func (ix *cardIndex) derive(t *TaskRecord) cardWork {
	key, pid := t.DedupKey, ix.productID
	if batch, repo, ok := repositoryTaskParts(key); ok {
		return cardWork{name: ix.canon(repo), source: "repository task", subject: "repository-task:" + batch}
	}
	automation := func(about, source, subject string) cardWork {
		if about == ix.auto {
			about = ""
		}
		return cardWork{name: ix.auto, about: about, source: source, subject: subject}
	}
	switch {
	case strings.HasPrefix(key, "defect:"):
		if k, _, _, ok := parseDefectCardKey(key); ok {
			if d := ix.defects[k]; d != nil && d.ProductID == pid {
				return cardWork{name: ix.canon(d.Repo), source: "defect", subject: "defect:" + k}
			}
		}
	case strings.HasPrefix(key, plannerKeyPrefix):
		if p, src, ok := plannerKeyParts(key); ok && p == pid {
			if ref, isPR := plannerSourcePR(key); isPR {
				return automation(ix.canon(repoOfRef(ref)), "planner", strings.ToLower(ref))
			}
			return automation("", "planner", "bundle:"+strings.ToLower(src))
		}
	case strings.HasPrefix(key, bundlePrefix):
		if p, bk, ok := bundleOfCard(key); ok && p == pid {
			subject := "bundle:" + strings.ToLower(bk)
			if ref, isPR := strings.CutPrefix(strings.ToLower(bk), "pr:"); isPR {
				subject = ref // a bundle keyed by its own pull request joins that pull request's cards
			}
			return automation("", "bundle", subject)
		}
	case strings.HasPrefix(key, qaMergedPrefix):
		rest := key[len(qaMergedPrefix):]
		if p, tail, ok := strings.Cut(rest, ":"); ok && p == pid {
			if h, c := strings.Index(tail, "#"), strings.LastIndex(tail, ":"); h > 0 && c > h {
				return automation(ix.canon(tail[:h]), "merged run", strings.ToLower(tail[:c]))
			}
		}
	case strings.HasPrefix(key, qaRunPrefix):
		if strings.HasPrefix(key[len(qaRunPrefix):], pid+"/") && strings.HasSuffix(key, ":"+prJobE2ERun) {
			return automation("", "QA run", "")
		}
	case strings.HasPrefix(key, stagingCreatePrefix):
		if strings.HasPrefix(key[len(stagingCreatePrefix):], pid+":") {
			return automation("", "QA create", "")
		}
	case strings.HasPrefix(key, policyKeyPrefix):
		if strings.Contains(key, "/") { // it lands in the backend policy repository (D-167)
			if name := ix.canon(policyReposFromEnv(func(string, ...any) {})[policyKindBE]); name != "" {
				return cardWork{name: name, source: "policy"}
			}
			return cardWork{}
		}
	}
	if repo, ref, job, ok := prKeyRepo(key); ok {
		about := ix.canon(repo)
		if about == "" {
			return cardWork{}
		}
		if job == prJobE2EBuild {
			return automation(about, "E2E automation", strings.ToLower(ref))
		}
		return cardWork{name: about, source: "pull request", subject: strings.ToLower(ref)}
	}
	return cardWork{}
}

// prKeyRepo splits a pull-request card's key, owner/repo#n:job or owner/repo@sha:job (PREvent.Key,
// braintown_consumer.go). It checks the number or the commit, so a key of another shape is not one.
func prKeyRepo(key string) (repo, ref, job string, ok bool) {
	i := strings.LastIndex(key, ":")
	if i <= 0 {
		return "", "", "", false
	}
	head, job := key[:i], key[i+1:]
	sep := strings.LastIndexAny(head, "#@")
	if sep <= 0 || sep == len(head)-1 {
		return "", "", "", false
	}
	tail := head[sep+1:]
	for _, r := range tail {
		digit := r >= '0' && r <= '9'
		hex := digit || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
		if (head[sep] == '#' && !digit) || (head[sep] == '@' && !hex) {
			return "", "", "", false
		}
	}
	if head[sep] == '#' && tail == "0" {
		return "", "", "", false
	}
	return head[:sep], head, job, job != ""
}

// repoOfRef is the repository of an owner/repo#n reference.
func repoOfRef(ref string) string {
	if h := strings.LastIndex(ref, "#"); h > 0 {
		return ref[:h]
	}
	return ref
}

// cardRepo is one card's CardRepo: the derived repository, its state and kind, and the related lists.
func (ix *cardIndex) cardRepo(t *TaskRecord) *CardRepo {
	w := ix.work(t)
	c := &CardRepo{Name: w.name, About: w.about, Source: w.source, State: cardStateNone}
	if w.name != "" {
		c.State = cardStateGone
		if indexFold(ix.m.Repos, w.name) >= 0 {
			c.State = cardStatePlain
			c.Kind = ix.m.RepoKinds[strings.ToLower(w.name)]
		}
	}
	repos, tasks := ix.related(t, w)
	if len(repos) > cardRelatedMax {
		c.MoreRepos, repos = len(repos)-cardRelatedMax, repos[:cardRelatedMax]
	}
	c.Repos = repos
	if len(tasks) > cardRelatedMax {
		c.MoreTasks, tasks = len(tasks)-cardRelatedMax, tasks[:cardRelatedMax]
	}
	for _, x := range tasks {
		if cardIDPattern.MatchString(x.ID) {
			c.Tasks = append(c.Tasks, CardRepoTask{ID: x.ID, Title: afLineText(x.Title, 90), Status: x.Status})
		}
	}
	return c
}

// related is a card's related repositories and tasks (§2.2). Only this product's cards and
// pull-request rows contribute, so a link a pull-request author wrote to an unknown pull request
// adds nothing. The card's own repositories are left out.
func (ix *cardIndex) related(t *TaskRecord, w cardWork) (repos []string, tasks []*TaskRecord) {
	byID := map[string]*TaskRecord{}
	set := map[string]bool{}
	addTasks := func(list []*TaskRecord) {
		for _, x := range list {
			if x.ID != t.ID {
				byID[x.ID] = x
			}
		}
	}
	addRepo := func(r string) {
		if c := ix.canon(r); c != "" {
			set[c] = true
		}
	}
	rows := func(list []PullRequest) {
		for _, r := range list {
			addRepo(r.Repo)
			addTasks(ix.tasksOf(strings.ToLower(r.Repo) + "#" + itoa(r.Number)))
			for _, l := range r.Links {
				if lr, ok := ix.prRow(strings.ToLower(l)); ok {
					addRepo(lr.Repo)
					addTasks(ix.tasksOf(strings.ToLower(l)))
				}
			}
		}
	}
	if w.subject != "" {
		addTasks(ix.tasksOf(w.subject))
		switch {
		case strings.HasPrefix(w.subject, "defect:"):
			if d := ix.defects[strings.TrimPrefix(w.subject, "defect:")]; d != nil {
				for _, r := range d.TargetRepos {
					addRepo(r)
				}
			}
		case strings.HasPrefix(w.subject, "bundle:"):
			rows(ix.bundleRows(strings.TrimPrefix(w.subject, "bundle:")))
		default:
			if row, ok := ix.prRow(w.subject); ok {
				rows([]PullRequest{row})
				if row.BundleKey != "" {
					bk := strings.ToLower(row.BundleKey)
					rows(ix.bundleRows(bk))
					addTasks(ix.tasksOf("bundle:" + bk))
				}
			}
		}
	}
	for _, x := range byID {
		xw := ix.work(x)
		addRepo(xw.name)
		addRepo(xw.about)
	}
	delete(set, w.name)
	delete(set, w.about)
	for r := range set {
		repos = append(repos, r)
	}
	sort.Slice(repos, func(i, j int) bool { return strings.ToLower(repos[i]) < strings.ToLower(repos[j]) })
	for _, x := range byID {
		tasks = append(tasks, x)
	}
	sort.Slice(tasks, func(i, j int) bool {
		if tasks[i].Ordinal != tasks[j].Ordinal {
			return tasks[i].Ordinal < tasks[j].Ordinal
		}
		return tasks[i].ID < tasks[j].ID
	})
	return repos, tasks
}

// decorateCardsRepoLocked puts the repository on the given cards. ix nil means the single-card path,
// which has no walk to share: it builds the index of that one card (buildCardIndexFor). Caller holds s.mu.
func (s *MemStore) decorateCardsRepoLocked(cards []BoardCard, byID map[string]*TaskRecord, m *Master, productID string, ix *cardIndex) {
	if len(cards) == 0 {
		return
	}
	for i := range cards {
		t := byID[cards[i].ID]
		if t == nil {
			continue
		}
		cix := ix
		if cix == nil {
			cix = s.buildCardIndexFor(m, productID, t)
		}
		cards[i].Repo = cix.cardRepo(t)
		if b, entry, ok := s.repositoryEntryLocked(*t); ok {
			cards[i].Repo.Branch, cards[i].Repo.Commit = entry.Branch, entry.Commit
			cards[i].Repo.IssueURL = entry.IssueURL()
			cards[i].Repo.ReceiptURL = "products/" + b.Product + "/board/repository-task/" + b.ID
			if entry.PR != nil && entry.PR.Number > 0 {
				cards[i].Repo.PullURL = repositoryPullURL(entry.Repository, entry.PR.Number)
				cards[i].Repo.PullText = "PR #" + itoa(entry.PR.Number)
			}
			if entry.State != "published" {
				withoutMoveWhy(&cards[i], ColWorking, "Publish the GitHub issue before starting this task.")
			}
		}
	}
}

// shortRepo is the text after the last slash of a repository name: the part a chip shows first.
func shortRepo(name string) string {
	if i := strings.LastIndex(name, "/"); i >= 0 && i < len(name)-1 {
		return name[i+1:]
	}
	return name
}

// repoCheckViews is the verified state of every linked entry of a product, keyed by the entry as
// stored. now is the caller's clock.
func repoCheckViews(m Master, now time.Time) map[string]RepoCheckView {
	out := make(map[string]RepoCheckView, len(m.Repos))
	for _, r := range m.Repos {
		c, ok := m.RepoChecks[strings.ToLower(strings.TrimSpace(r))]
		out[r] = repoCheckView(c, ok, now)
	}
	return out
}
