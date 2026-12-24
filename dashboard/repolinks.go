package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Linked repositories (D-127, docs/designs/product-repositories.md). Master.Repos decides which
// pull requests GAOS acts on, which repositories auto-fix may target and where a bearer client may
// plan PR cards. An auto-fix admin links and unlinks them from the product page; naming one at
// creation is an admin action with the same checks.

const (
	// repoLinkCap is the most repositories one product links.
	repoLinkCap = 64
	// repoLinkPerMinute caps link attempts per instance: each one spends forge calls (as D-124's re-sync).
	repoLinkPerMinute = 10
	entryHelp         = "Write a repository as owner/repo, or host/path on the GitLab host."
)

// repoLinkTimeout bounds each forge read of a link; a variable so a test can shorten it.
var repoLinkTimeout = 15 * time.Second

// repoRefusal is a refusal with its HTTP status and the exact text the toast shows.
type repoRefusal struct {
	Status int
	Msg    string
}

func (e repoRefusal) Error() string { return e.Msg }

// isPlaceholder reports the entry CreateProduct invents for an empty Repository field (loop/<slug>).
func isPlaceholder(entry string) bool {
	first, _, _ := strings.Cut(strings.TrimSpace(entry), "/")
	return strings.EqualFold(first, "loop")
}

// linkableEntry returns the trimmed entry, or the refusal that says why it cannot be linked.
func linkableEntry(entry string) (string, error) {
	e := strings.TrimSpace(entry)
	bad := repoRefusal{http.StatusUnprocessableEntity, entryHelp}
	if e == "" || len(e) > gitLabEntryMax || strings.IndexFunc(e, unicode.IsControl) >= 0 {
		return "", bad
	}
	if !repoOK(e) {
		return "", bad
	}
	for _, seg := range strings.Split(e, "/") {
		if seg == "." || seg == ".." {
			return "", bad
		}
	}
	if isPlaceholder(e) {
		return "", repoRefusal{http.StatusUnprocessableEntity, "loop/… is a placeholder, not a repository."}
	}
	return e, nil
}

// cleanEntry is a submitted entry made safe to match and to echo: trimmed, control characters
// dropped, capped. Unlink matches with it, without parsing.
func cleanEntry(entry string) string {
	e := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, entry)
	e = strings.TrimSpace(e)
	if len(e) > gitLabEntryMax {
		e = e[:gitLabEntryMax]
	}
	return e
}

// indexFold is the index of e in list, compared trimmed and without regard to case; -1 if absent.
func indexFold(list []string, e string) int {
	for i, r := range list {
		if strings.EqualFold(strings.TrimSpace(r), strings.TrimSpace(e)) {
			return i
		}
	}
	return -1
}

// otherOwnerLocked names the product, other than self, that links e ("" for none). s.mu is held.
func (s *MemStore) otherOwnerLocked(self, e string) string {
	for _, m := range s.masters {
		if m.ID != self && indexFold(m.Repos, e) >= 0 {
			return s.productName(m.ID)
		}
	}
	return ""
}

// SetRepoLinked links (linked=true) or unlinks one repository of a product (D-127). pin is the
// GitLab project id the route read at link time (0 for GitHub, and for an unlink).
func (s *MemStore) SetRepoLinked(ctx context.Context, productID, entry string, linked bool, pin int64, check *RepoCheck, actor string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.masterPtr(productID)
	if m == nil {
		return Result{}, ErrNotFound
	}
	alias := actorAlias(actor)
	name := s.productName(productID)
	var ev Event
	var toast string
	if linked {
		e, err := linkableEntry(entry)
		if err != nil {
			return Result{}, err
		}
		if i := indexFold(m.Repos, e); i >= 0 {
			return Result{}, repoRefusal{http.StatusConflict, "Already linked: " + strings.TrimSpace(m.Repos[i]) + "."}
		}
		if other := s.otherOwnerLocked(productID, e); other != "" {
			return Result{}, repoRefusal{http.StatusConflict, e + " is linked to " + other +
				". Unlink it there first: only the first product would get its events."}
		}
		if len(m.Repos) >= repoLinkCap {
			return Result{}, repoRefusal{http.StatusUnprocessableEntity, "A product links at most 64 repositories."}
		}
		text := name + ": repository " + e + " linked by " + alias
		if forgeOfEntry(e) == forgeGitLab && pin > 0 {
			key := strings.ToLower(e)
			if old := m.GitLabProjects[key]; old != 0 && old != pin {
				return Result{}, repoRefusal{http.StatusConflict, e + " now names another GitLab project (id " +
					strconv.FormatInt(pin, 10) + "; this product pinned " + strconv.FormatInt(old, 10) +
					"). Unlink it, then link it again to accept the new project."}
			}
			if m.GitLabProjects == nil {
				m.GitLabProjects = map[string]int64{}
			}
			m.GitLabProjects[key] = pin
			text += " (GitLab project " + strconv.FormatInt(pin, 10) + ")"
		}
		m.Repos = append(m.Repos, e)
		if check != nil {
			// D-139: the first verified state is stored in this same mutation.
			if m.RepoChecks == nil {
				m.RepoChecks = map[string]RepoCheck{}
			}
			c := *check
			c.By = alias
			m.RepoChecks[strings.ToLower(e)] = c
		}
		ev = s.emit(RecordUpdated, productID, text, KindInfo, EventPayload{Actor: alias, Rule: "repo-link"})
		toast = "Linked " + e + "."
	} else {
		i := indexFold(m.Repos, cleanEntry(entry))
		if i < 0 {
			return Result{}, repoRefusal{http.StatusNotFound, "Not linked: " + cleanEntry(entry) + "."}
		}
		stored := strings.TrimSpace(m.Repos[i])
		m.Repos = append(append([]string(nil), m.Repos[:i]...), m.Repos[i+1:]...)
		key := strings.ToLower(stored)
		delete(m.RepoKinds, key)
		delete(m.ReviewOff, key)
		delete(m.RepoChecks, key) // D-139: a re-link starts unchecked
		if !glListsEntry(*m, stored) {
			delete(m.GitLabProjects, key)
		}
		text := name + ": repository " + stored + " unlinked by " + alias
		if i == 0 && len(m.Repos) > 0 {
			text += "; " + strings.TrimSpace(m.Repos[0]) + " is now the primary repository"
		}
		ev = s.emit(RecordUpdated, productID, text, KindInfo, EventPayload{Actor: alias, Rule: "repo-unlink"})
		toast = "Unlinked " + stored + "."
	}
	// BR-10: a downward band crossing emits ReadinessDropped; an empty list costs 8 points.
	evs := append([]Event{ev}, s.evaluateReadiness(productID, *m)...)
	c := m.Clone()
	return Result{Master: &c, NewEvents: evs, Toast: toast}, nil
}

// ---------------------------------------------------------------- forge reads

// errNotThatRepo is a forge answer that names another repository than the one asked for.
var errNotThatRepo = errors.New("the forge's answer names another repository")

// repoFacts is what a link learns from the read check.
type repoFacts struct {
	Private, Internal bool
	ProjectID         int64 // GitLab only
}

// writeAccess is what the write check learns.
type writeAccess int

const (
	writeUnknown writeAccess = iota
	writeYes
	writeNo
)

// The three narrow seams of the route; *forges implements them, and a test fake may.
type repoReader interface {
	repoReadable(ctx context.Context, entry string) (repoFacts, error)
}
type repoWriter interface {
	repoWritable(ctx context.Context, entry string) (writeAccess, error)
}
type gitLabForgetter interface{ forgetGitLab(entry string) }

// repoReadable reads the entry with the router's review client of its forge.
func (f *forges) repoReadable(ctx context.Context, entry string) (repoFacts, error) {
	ref, ok := parseRepo(entry)
	if !ok || f == nil {
		return repoFacts{}, errNoForge
	}
	if ref.Forge == forgeGitLab {
		if f.gl == nil {
			return repoFacts{}, errNoForge
		}
		p, err := f.gl.projectFacts(ctx, ref.Path)
		if err != nil {
			return repoFacts{}, err
		}
		if p.ID <= 0 || !strings.EqualFold(p.PathWithNamespace, ref.Path) {
			return repoFacts{}, errNotThatRepo
		}
		return repoFacts{Private: p.Visibility == "private", Internal: p.Visibility == "internal", ProjectID: p.ID}, nil
	}
	if f.gh == nil {
		return repoFacts{}, errNoForge
	}
	owner, name, _ := splitRepoEntry(entry)
	g, err := f.gh.repoFacts(ctx, owner, name)
	if err != nil {
		return repoFacts{}, err
	}
	if g.Permissions == nil || !strings.EqualFold(g.FullName, entry) {
		return repoFacts{}, errNotThatRepo
	}
	return repoFacts{Private: g.Private}, nil
}

// repoWritable asks the WRITE client of the entry's forge (f.ghw.c, f.glw.c: never glFor, which
// prefers the review client). GitHub's permissions describe the token's account.
func (f *forges) repoWritable(ctx context.Context, entry string) (writeAccess, error) {
	ref, ok := parseRepo(entry)
	if !ok || f == nil {
		return writeUnknown, errNoForge
	}
	if ref.Forge == forgeGitLab {
		if f.glw == nil {
			return writeUnknown, errNoForge
		}
		p, err := f.glw.c.projectFacts(ctx, ref.Path)
		if err != nil {
			return writeUnknown, err
		}
		if p.ID <= 0 || !strings.EqualFold(p.PathWithNamespace, ref.Path) {
			return writeUnknown, errNotThatRepo
		}
		return p.writeAccess(), nil
	}
	if f.ghw == nil {
		return writeUnknown, errNoForge
	}
	owner, name, _ := splitRepoEntry(entry)
	g, err := f.ghw.c.repoFacts(ctx, owner, name)
	if err != nil {
		return writeUnknown, err
	}
	if g.Permissions == nil || !strings.EqualFold(g.FullName, entry) {
		return writeUnknown, errNotThatRepo
	}
	if g.Permissions.Push {
		return writeYes, nil
	}
	return writeNo, nil
}

// forgetGitLab evicts the entry's cached project id from every GitLab client of the router.
func (f *forges) forgetGitLab(entry string) {
	if f == nil {
		return
	}
	if f.gl != nil {
		f.gl.forget(entry)
	}
	if f.glw != nil {
		f.glw.c.forget(entry)
	}
}

// ---------------------------------------------------------------- the route

var tabNameRe = regexp.MustCompile(`^[a-z]{1,16}$`)

// repoLinkAllowed records one link attempt unless the instance already made repoLinkPerMinute in
// the last minute.
func (s *server) repoLinkAllowed(now time.Time) bool {
	s.repoLinkMu.Lock()
	defer s.repoLinkMu.Unlock()
	kept := s.repoLinkAt[:0]
	for _, t := range s.repoLinkAt {
		if now.Sub(t) < time.Minute {
			kept = append(kept, t)
		}
	}
	s.repoLinkAt = kept
	if len(s.repoLinkAt) >= repoLinkPerMinute {
		return false
	}
	s.repoLinkAt = append(s.repoLinkAt, now)
	return true
}

func forgeName(entry string) string {
	if forgeOfEntry(entry) == forgeGitLab {
		return "GitLab"
	}
	return "GitHub"
}

// ownerOfEntry is the text before the last "/".
func ownerOfEntry(e string) string {
	if i := strings.LastIndex(e, "/"); i > 0 {
		return e[:i]
	}
	return ""
}

// ownerWarnings are the link's warnings, in the design's order (§2.3 step 6.5).
func ownerWarnings(m Master, masters []Master, names func(string) string, e string, f repoFacts) []string {
	var out []string
	switch {
	case f.Internal:
		out = append(out, "It is visible to every account on the GitLab host.")
	case !f.Private:
		out = append(out, "It is a public repository.")
	}
	owner := ownerOfEntry(e)
	var owners []string
	for _, r := range m.Repos {
		if repoOK(strings.TrimSpace(r)) && !isPlaceholder(r) {
			owners = append(owners, ownerOfEntry(strings.TrimSpace(r)))
		}
	}
	if len(owners) > 0 {
		match := false
		for _, o := range owners {
			if strings.EqualFold(o, owner) {
				match = true
			}
		}
		if !match {
			out = append(out, "None of this product's other repositories shares its owner ("+owner+").")
		}
	}
	for _, o := range masters {
		if o.ID == m.ID {
			continue
		}
		if indexFold(o.AutoFix.TargetRepos, e) >= 0 || indexFold(o.AutoFix.AutomationRepos, e) >= 0 {
			out = append(out, names(o.ID)+" lists it as an auto-fix target or automation repository.")
		}
	}
	return out
}

func writeNote(entry string, w writeAccess, err error, has bool) string {
	switch {
	case !has:
		return "No write token for " + forgeName(entry) + " on this instance: reviews only."
	case err != nil || w == writeUnknown:
		return "The write token's access could not be confirmed."
	case w == writeYes:
		return "The write token's account can push to it."
	}
	return "The write token's account cannot push to it: auto-fix branches, labels and draft pull requests will fail there."
}

// handleRepoLink is POST /products/{id}/repos (D-127): an auto-fix admin links or unlinks one repository.
func (s *server) handleRepoLink(w http.ResponseWriter, r *http.Request) {
	ss, _ := sessionOf(r)
	id := r.PathValue("id")
	action, shown := "", ""
	refuse := func(status int, msg string) {
		log.Printf("repolinks: refused %d %s %s %q by %s", status, action, id, shown, actorAlias(ss.Email))
		s.retargetFail(w, r, status, msg)
	}
	if !requestAdmin(r) {
		refuse(http.StatusForbidden, "Only an auto-fix admin can change the linked repositories.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		refuse(http.StatusBadRequest, "The form could not be read.")
		return
	}
	action, shown = r.PostFormValue("action"), cleanEntry(r.PostFormValue("entry"))
	tab := r.PostFormValue("tab")
	if !tabNameRe.MatchString(tab) {
		tab = "brd"
	}
	if action != "link" && action != "unlink" && action != "check" && action != "kind" && action != "review" {
		refuse(http.StatusBadRequest, "Unknown action.")
		return
	}
	if _, ro := s.mut(r).(readOnly); ro {
		refuse(http.StatusConflict, "This view is a replay; nothing is written.")
		return
	}
	ctx := r.Context()
	m, err := s.store.Master(ctx, id)
	if errors.Is(err, ErrNotFound) {
		refuse(http.StatusNotFound, "No such product.")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if action == "kind" {
		s.repoKind(w, r, ss, id, m, shown, tab, refuse)
		return
	}
	if action == "review" {
		s.repoReview(w, r, ss, id, shown, tab, refuse)
		return
	}
	if action == "check" {
		s.repoCheck(w, r, ss, id, m, shown, tab, refuse)
		return
	}
	entry, note := shown, ""
	var warnings []string
	var pin int64
	var check *RepoCheck
	if action == "link" {
		e, err := linkableEntry(r.PostFormValue("entry"))
		if err != nil {
			var rr repoRefusal
			errors.As(err, &rr)
			refuse(rr.Status, rr.Msg)
			return
		}
		entry = e
		if !s.repoLinkAllowed(time.Now()) {
			refuse(http.StatusTooManyRequests, "Too many link attempts in the last minute. Try again in a minute.")
			return
		}
		// The read check runs on the review router only: the pull-request flow reads and posts with it.
		if !forgeHas(s.codeSrc, e) {
			refuse(http.StatusUnprocessableEntity, "No review token for "+forgeName(e)+" on this instance: GAOS could not review its pull requests.")
			return
		}
		rd, ok := s.codeSrc.(repoReader)
		if !ok {
			refuse(http.StatusUnprocessableEntity, "This instance cannot check access to "+e+".")
			return
		}
		rctx, cancel := context.WithTimeout(ctx, repoLinkTimeout)
		facts, err := rd.repoReadable(rctx, e)
		cancel()
		if err != nil {
			status, msg := readRefusal(e, err)
			refuse(status, msg)
			return
		}
		pin = facts.ProjectID
		has := forgeHasWrite(s.fixWriter, e)
		var wa writeAccess
		var werr error
		if wr, ok := s.fixWriter.(repoWriter); ok && has {
			wctx, cancel := context.WithTimeout(ctx, repoLinkTimeout)
			wa, werr = wr.repoWritable(wctx, e)
			cancel()
		} else {
			has = false
		}
		note = writeNote(e, wa, werr, has)
		check = &RepoCheck{Read: true, Write: writeStateOf(wa, werr, has), Note: note, At: time.Now().Unix()}
		masters, _ := s.store.Masters(ctx)
		products, _ := s.store.Products(ctx)
		warnings = ownerWarnings(m, masters, func(pid string) string { return productNameOf(products, pid) }, e, facts)
	} else if i := indexFold(m.Repos, shown); i >= 0 {
		entry = strings.TrimSpace(m.Repos[i])
	}
	res, err := s.mut(r).SetRepoLinked(ctx, id, entry, action == "link", pin, check, ss.Email)
	if err != nil {
		var rr repoRefusal
		switch {
		case errors.As(err, &rr):
			refuse(rr.Status, rr.Msg)
		case errors.Is(err, ErrNotFound):
			refuse(http.StatusNotFound, "No such product.")
		default:
			s.fail(w, r, err)
		}
		return
	}
	if action == "link" {
		parts := append([]string{res.Toast, note}, warnings...)
		res.Toast = strings.Join(parts, " ")
	} else if forgeOfEntry(entry) == forgeGitLab {
		for _, src := range []any{s.codeSrc, s.fixWriter} {
			if g, ok := src.(gitLabForgetter); ok {
				g.forgetGitLab(entry)
			}
		}
	}
	if s.btConsumer != nil {
		s.btConsumer.forgetRepos()
	}
	s.renderBOAfter(w, r, res, id, tab)
}

// readRefusal maps a failed read check to its status and toast (§2.3 step 6.3).
func readRefusal(e string, err error) (int, string) {
	var ge *ghError
	switch {
	case errors.Is(err, errNotThatRepo):
		return http.StatusUnprocessableEntity, "The forge's answer for " + e + " was not that repository."
	case errors.Is(err, errTokenCannotRead):
		return http.StatusUnprocessableEntity, "The token GAOS reads with cannot read " + e + ". Give its account access first."
	case errors.As(err, &ge) && (ge.Status == 401 || ge.Status == 403 || ge.Status == 404):
		return http.StatusUnprocessableEntity, "The token GAOS reads with cannot read " + e + ". Give its account access first."
	case errors.As(err, &ge) && ge.Status >= 300 && ge.Status < 400:
		return http.StatusUnprocessableEntity, e + " has moved (the forge answered a redirect). Link its new name."
	}
	return http.StatusFailedDependency, "The forge did not answer; try again in a minute."
}

// repoLinkState is the server's link rate window (D-127).
type repoLinkState struct {
	repoLinkMu sync.Mutex
	repoLinkAt []time.Time
}

// repoCountText is the product header's repository count (D-127): the block holds the full list.
func repoCountText(n int) string {
	switch n {
	case 0:
		return "no repository linked"
	case 1:
		return "1 repository"
	}
	return strconv.Itoa(n) + " repositories"
}

// repoNotes flags each linked entry for the block (§2.5): a placeholder, another product that also
// links it, the auto-fix lists that also name it, an entry that does not parse.
func repoNotes(m Master, masters []Master, products []Product) map[string]string {
	out := map[string]string{}
	target, why := automationTarget(m)
	for _, r := range m.Repos {
		var n []string
		e := strings.TrimSpace(r)
		switch {
		case isPlaceholder(e):
			n = append(n, "placeholder: unlink it once a real repository is linked")
		case !repoOK(e):
			n = append(n, "does not parse")
		}
		for _, o := range masters {
			if o.ID != m.ID && indexFold(o.Repos, e) >= 0 {
				n = append(n, "also linked to "+productNameOf(products, o.ID)+": only the first product gets its events")
			}
		}
		if indexFold(m.AutoFix.TargetRepos, e) >= 0 {
			n = append(n, "also an auto-fix target")
		}
		if indexFold(m.AutoFix.AutomationRepos, e) >= 0 {
			n = append(n, "also an automation repository")
		}
		if target != "" && strings.EqualFold(target, e) { // D-170
			n = append(n, "the automation script builder writes here")
		} else if target == "" && containsFold(automationRepos(m), e) {
			n = append(n, "the automation script builder does not write here: "+why)
		}
		if len(n) > 0 {
			out[r] = strings.Join(n, " · ")
		}
	}
	return out
}

// writeStateOf is the write half of a check from what the write probe returned: no write client
// is "none", a failed probe is "unknown", and otherwise what the forge answered.
func writeStateOf(wa writeAccess, werr error, has bool) string {
	switch {
	case !has:
		return checkWriteNone
	case werr != nil:
		return checkWriteUnknown
	case wa == writeYes:
		return checkWriteYes
	case wa == writeNo:
		return checkWriteNo
	}
	return checkWriteUnknown
}

// repoCheck is the "check" action of POST /products/{id}/repos (D-139 §2.3, steps 6-11). The steps
// before it (admin, body cap, whitelist, replay, the product) are handleRepoLink's own. The forge
// target is always the stored entry, never the form's text.
func (s *server) repoCheck(w http.ResponseWriter, r *http.Request, ss session, id string, m Master, shown, tab string, refuse func(int, string)) {
	i := indexFold(m.Repos, shown)
	if i < 0 {
		refuse(http.StatusNotFound, "Not linked: "+shown+".")
		return
	}
	stored := strings.TrimSpace(m.Repos[i])
	key := strings.ToLower(stored)
	if !s.repoLinkAllowed(time.Now()) {
		refuse(http.StatusTooManyRequests, "Too many link attempts in the last minute. Try again in a minute.")
		return
	}
	if !forgeHas(s.codeSrc, stored) {
		refuse(http.StatusUnprocessableEntity, "No review token for "+forgeName(stored)+" on this instance: GAOS could not review its pull requests.")
		return
	}
	rd, ok := s.codeSrc.(repoReader)
	if !ok {
		refuse(http.StatusUnprocessableEntity, "This instance cannot check access to "+stored+".")
		return
	}
	ctx := r.Context()
	rctx, cancel := context.WithTimeout(ctx, repoLinkTimeout)
	facts, err := rd.repoReadable(rctx, stored)
	cancel()
	c := RepoCheck{At: time.Now().Unix()}
	var ge *ghError
	switch {
	case errors.As(err, &ge) && ge.Limited:
		// The forge asked GAOS to slow down: it did not answer, so nothing is recorded.
		refuse(http.StatusFailedDependency, "The forge is rate-limiting GAOS; try again in a minute.")
		return
	case err != nil:
		status, msg := readRefusal(stored, err)
		if status == http.StatusFailedDependency {
			refuse(status, msg) // a timeout or an error that is not an access answer
			return
		}
		c.Write, c.Note = checkWriteUnknown, msg // an access answer is a result
	case forgeOfEntry(stored) == forgeGitLab && facts.ProjectID > 0 && m.GitLabProjects[key] != 0 && m.GitLabProjects[key] != facts.ProjectID:
		// The path names another project than the pinned one; the flows refuse it too. A check never writes a pin.
		c.Write = checkWriteUnknown
		c.Note = stored + " now names another GitLab project (id " + strconv.FormatInt(facts.ProjectID, 10) +
			"; this product pinned " + strconv.FormatInt(m.GitLabProjects[key], 10) + ")."
	default:
		c.Read = true
		has := forgeHasWrite(s.fixWriter, stored)
		var wa writeAccess
		var werr error
		if wr, ok := s.fixWriter.(repoWriter); ok && has {
			wctx, cancel := context.WithTimeout(ctx, repoLinkTimeout)
			wa, werr = wr.repoWritable(wctx, stored)
			cancel()
		} else {
			has = false
		}
		// A probe that did not answer is recorded as unknown, never as the earlier
		// answer: the record carries a fresh time, so an old "yes" would read as just verified.
		c.Write = writeStateOf(wa, werr, has)
		c.Note = writeNote(stored, wa, werr, has)
	}
	res, err := s.mut(r).SetRepoCheck(ctx, id, stored, c, ss.Email)
	if err != nil {
		var rr repoRefusal
		switch {
		case errors.As(err, &rr):
			refuse(rr.Status, rr.Msg)
		case errors.Is(err, ErrNotFound):
			refuse(http.StatusNotFound, "No such product.")
		default:
			s.fail(w, r, err)
		}
		return
	}
	if !c.Read && c.Note != "" {
		res.Toast = c.Note
	}
	s.renderBOAfter(w, r, res, id, tab)
}
