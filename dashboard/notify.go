package main

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// The notification service (D-088, docs/designs/gaos-pr-agent-flows.md §8.3-8.4).
//
// A finding that needs a person is sent as ONE line and the card's id, then at
// most two links (D-109): the pull request on GitHub and the card in GAOS. The
// findings stay on the card, and no code is pasted into a chat. The destination
// is the contact of the right account (the pull request's author for a review,
// the last committer for a failure), else the pinned group.
//
// One exception (D-130): a high or critical review alert goes to the product's
// default recipient, whatever its opt-in, and a single-number recipient also gets
// the review's high and critical findings, defanged and quoted (NotifyReviewAlert).
//
// A failed send never fails the work: the card already holds the finding, so
// the failure is recorded on the stream and the card's status is untouched.

// authorSource is the slice of the GitHub client that finds who to tell.
type authorSource interface {
	pullRequest(ctx context.Context, owner, repo string, number int) (ghPR, error)
	pullCommitAuthors(ctx context.Context, owner, repo string, number int) ([]string, error)
	commitAuthor(ctx context.Context, owner, repo, sha string) (string, error)
}

type notifier struct {
	st   Store
	wa   *waNotifier
	gh   authorSource // nil: every message goes to the group
	logf func(string, ...any)
	// tracker is the task-tracker link (D-104 §5.3, D-118): a login with no contact reaches the
	// person of the product's bound tracker with that checked GitHub login before the group.
	// nil: contacts only.
	tracker *trackerLink
	// publicURL is GAOS_PUBLIC_URL, validated (D-109): the base of a card link. "" means no link.
	publicURL string
	// noticeQ is the bell's queue (D-128, bell_notify.go), made in main.go's literal; nil
	// (every test literal) writes each notice directly. guard bounds bursts.
	noticeQ chan queuedNotice
	guard   noticeGuard
}

// cardLines are the links a card line ends with (D-109): the pull request's GitHub page when the
// card's key names one, then the card's own link. Each on its own line, so WhatsApp makes it
// clickable.
func (n *notifier) cardLines(t TaskRecord) string {
	var b strings.Builder
	key := t.DedupKey
	if src, ok := plannerSourcePR(key); ok {
		key = src + ":automation-planner"
	}
	if owner, repo, num, ok := prKeyParts(key); ok {
		b.WriteString("\n" + githubPRURL(owner, repo, num))
	}
	if u := cardURL(n.publicURL, t.ID); u != "" {
		b.WriteString("\n" + u)
	}
	return b.String()
}

// viaTracker is §5.3's second step. It applies only when the registry answered the group AND no
// contact exists for the login at all: a contact that filters a kind out keeps its opt-out. An
// approval and every bundle kind keep their group routing.
func (n *notifier) viaTracker(ctx context.Context, book ContactBook, productID, login, kind, dest, alias string) (string, string) {
	if dest != "" || n.tracker == nil || login == "" || kind == "e2e:approval" || strings.HasPrefix(kind, "bundle:") {
		return dest, alias
	}
	if _, ok := book.Find(productID, login); ok {
		return dest, alias
	}
	m, err := n.st.Master(ctx, productID)
	if err != nil {
		return dest, alias
	}
	c := n.tracker.connFor(m)
	if c == nil {
		return dest, alias
	}
	if p, ok := c.people.login(login); ok && p.usable() {
		return p.jid(), "ext:" + sanitizeIDPart(p.Username)
	}
	return dest, alias
}

// notifyTo sends one line about a card to a destination chosen by the caller ("" is the group),
// and records it under the alias. The bundle's QA notice uses it (D-104 §5.2).
func (n *notifier) notifyTo(ctx context.Context, t TaskRecord, kind, text, dest, alias string) {
	n.raise(ctx, t.DeskID, kind, text, " · card "+t.ID, noticeRefOf(t), t.ID) // D-128: the bell first
	if n == nil || n.wa == nil || !n.wa.covers(t.DeskID) {
		return
	}
	if quietNotice(kind) {
		n.logf("wa: quiet %s not sent", kind) // D-123: no news is good news
		return
	}
	if bellOnlyNotice(kind) {
		n.logf("wa: %s kept in GAOS only, not sent", kind) // D-129: the bell holds it
		return
	}
	n.sendCard(ctx, t.DeskID, kind, text+" · card "+t.ID+n.cardLines(t), dest, alias, waMaxText)
}

// sendCard sends a fully composed text and records the outcome (D-130 §3.6). "" is the group. It
// filters nothing: the bell, covers, the quiet and bell-only checks and the routing stay with each
// caller, in that order.
func (n *notifier) sendCard(ctx context.Context, productID, kind, text, dest, alias string, max int) {
	if dest == "" {
		alias = "group"
	}
	err := n.wa.sendMax(ctx, dest, text, max)
	outcome := "accepted"
	if err != nil {
		outcome = "failed"
	}
	n.logf("wa: notify %s %s", alias, map[bool]string{true: "sent", false: "failed"}[err == nil])
	if _, rerr := n.st.RecordNotification(ctx, productID, alias, kind, outcome); rerr != nil {
		n.logf("wa: the notification could not be recorded")
	}
}

// whoFor finds the account a notification is for (D-110 §6.2). personless reports a line that has,
// by its nature, nobody behind it -- a QA run's defect -- and may reach the product's default
// recipient. Any failed lookup answers ("", false): the group.
func (n *notifier) whoFor(ctx context.Context, t TaskRecord, kind string) (login string, personless bool) {
	// An approval notice is for whoever approves specs in the QA Inbox, not for the
	// committer: it goes to the group.
	if kind == "e2e:approval" || n.gh == nil || t.DedupKey == "" {
		return "", false
	}
	// A QA test run started through the API (qa-run/...) has nobody behind it either (v0.74.4): its
	// failure line goes to the product's default recipient, else the group.
	if strings.HasPrefix(t.DedupKey, qaRunPrefix) {
		return "", true
	}
	if strings.HasPrefix(t.DedupKey, "defect:") {
		key, _, _, ok := parseDefectCardKey(t.DedupKey)
		if !ok {
			return "", false
		}
		d, err := n.st.DefectByKey(ctx, t.DeskID, key)
		if err != nil {
			return "", false
		}
		switch d.Kind {
		case DefectKindReview:
			owner, repo, num, ok := reviewPROf(d)
			if !ok {
				return "", false
			}
			if pr, err := n.gh.pullRequest(ctx, owner, repo, num); err == nil {
				return pr.User.Login, false
			}
			return "", false
		case DefectKindUnit:
			owner, repo, ok := ghOwnerRepo(d.Repo)
			if !ok || d.UnitSHA == "" {
				return "", false
			}
			if l, err := n.gh.commitAuthor(ctx, owner, repo, d.UnitSHA); err == nil {
				return l, false
			}
			return "", false
		default:
			return "", true // a QA run's defect: nobody opened it (D-110)
		}
	}
	key := t.DedupKey
	if src, ok := plannerSourcePR(key); ok {
		key = src + ":automation-planner"
	}
	if owner, repo, num, ok := prKeyParts(key); ok {
		if strings.HasPrefix(kind, "review:") || strings.HasPrefix(kind, "pr:") || strings.HasPrefix(kind, "automation:") {
			if pr, err := n.gh.pullRequest(ctx, owner, repo, num); err == nil {
				return pr.User.Login, false
			}
			return "", false
		}
		if as, err := n.gh.pullCommitAuthors(ctx, owner, repo, num); err == nil && len(as) > 0 {
			return as[0], false
		}
		return "", false
	}
	// A staging key: owner/repo@sha:e2e-run.
	if at := strings.Index(t.DedupKey, "@"); at > 0 {
		if owner, repo, ok := ghOwnerRepo(t.DedupKey[:at]); ok {
			rest := t.DedupKey[at+1:]
			if i := strings.Index(rest, ":"); i > 0 {
				if l, err := n.gh.commitAuthor(ctx, owner, repo, rest[:i]); err == nil {
					return l, false
				}
			}
		}
	}
	return "", false
}

// contactBook is the registry as the notifier reads it.
func (n *notifier) contactBook(ctx context.Context) ContactBook {
	book := ContactBook{}
	if cs, err := n.st.ListContacts(ctx); err == nil {
		for _, c := range cs {
			_ = book.Add(c)
		}
	}
	return book
}

// destFor turns a contact's destination into a gateway destination. "tracker" is the person's
// number in the product's bound task tracker, read at send time and never kept (BR-63, D-110,
// D-118); with no usable person it answers "" -- the group. Any other destination must still be a
// valid one (D-118 §7): a stored word GAOS no longer knows goes to the group, never to the gateway.
func (n *notifier) destFor(ctx context.Context, productID, login, dest string) string {
	if dest != DestTracker {
		if dest == "" {
			return ""
		}
		if _, err := normalizeDestination(dest); err != nil {
			return ""
		}
		return dest
	}
	if n.tracker == nil || login == "" {
		return ""
	}
	m, err := n.st.Master(ctx, productID)
	if err != nil {
		return ""
	}
	c := n.tracker.connFor(m)
	if c == nil {
		return ""
	}
	if p, ok := c.people.login(login); ok && p.usable() {
		return p.jid()
	}
	return ""
}

// route is §6.2's resolution for one card line.
func (n *notifier) route(ctx context.Context, t TaskRecord, kind string) (dest, alias string) {
	book := n.contactBook(ctx)
	login, personless := n.whoFor(ctx, t, kind)
	switch {
	case login != "":
		dest, alias = resolveDestination(book, t.DeskID, login, kind)
		dest = n.destFor(ctx, t.DeskID, login, dest)
		if dest == "" {
			alias = "group"
		}
		dest, alias = n.viaTracker(ctx, book, t.DeskID, login, kind, dest, alias)
	case personless:
		if c, ok := defaultRecipientOf(book, t.DeskID); ok && notifyOnWants(c, kind) {
			if dest = c.Destination; dest != "" {
				alias = c.Alias()
			}
		}
	}
	if dest == "" {
		alias = "group"
	}
	return dest, alias
}

// Notify sends one line about a card. kind is "review:<severity>",
// "e2e:failure" or "unit:failure".
func (n *notifier) Notify(ctx context.Context, t TaskRecord, kind, text string) {
	n.raise(ctx, t.DeskID, kind, text, " · card "+t.ID, noticeRefOf(t), t.ID) // D-128: the bell first
	if n == nil || n.wa == nil || !n.wa.covers(t.DeskID) {
		return // off, or the group is not linked to this product
	}
	if quietNotice(kind) {
		n.logf("wa: quiet %s not sent", kind) // D-123: no news is good news
		return
	}
	if bellOnlyNotice(kind) {
		n.logf("wa: %s kept in GAOS only, not sent", kind) // D-129: the bell holds it
		return
	}
	dest, alias := n.route(ctx, t, kind)
	n.sendCard(ctx, t.DeskID, kind, text+" · card "+t.ID+n.cardLines(t), dest, alias, waMaxText)
}

// NotifyPR sends one line about owner/repo#n on productID, for a fact with no card (D-100): a
// "pr:" kind goes to the pull request's author's contact, else the group; a "bundle:" kind to the
// group. It records a ContactNotified like Notify. Since D-109 a line about a named pull request ends
// "· <owner>/<repo>#<n>", then the pull request's GitHub URL and the card's link, each on its own
// line; a caller with no repository (a unit notice) keeps "· card <cardID>" or "· PR #<n>".
func (n *notifier) NotifyPR(ctx context.Context, productID, owner, repo string, num int, kind, text, cardID string) {
	// D-128: the bell first, with the same reference the WhatsApp line ends with.
	switch {
	case owner != "" && repo != "" && num > 0:
		ref := owner + "/" + repo + "#" + strconv.Itoa(num)
		n.raise(ctx, productID, kind, text, " · "+ref, ref, cardID)
	case cardID != "":
		n.raise(ctx, productID, kind, text, " · card "+cardID, "", cardID)
	case num > 0:
		n.raise(ctx, productID, kind, text, " · PR #"+strconv.Itoa(num), "#"+strconv.Itoa(num), "")
	default:
		n.raise(ctx, productID, kind, text, "", "", "")
	}
	if n == nil || n.wa == nil || !n.wa.covers(productID) {
		return
	}
	if quietNotice(kind) {
		n.logf("wa: quiet %s not sent", kind) // D-123: no news is good news
		return
	}
	if bellOnlyNotice(kind) {
		n.logf("wa: %s kept in GAOS only, not sent", kind) // D-129: the bell holds it
		return
	}
	login := ""
	if strings.HasPrefix(kind, "pr:") && forgeHas(n.gh, owner+"/"+repo) {
		if pr, err := n.gh.pullRequest(ctx, owner, repo, num); err == nil {
			login = pr.User.Login
		}
	}
	book := n.contactBook(ctx)
	dest, alias := resolveDestination(book, productID, login, kind)
	dest = n.destFor(ctx, productID, login, dest)
	if dest == "" {
		alias = "group"
	}
	dest, alias = n.viaTracker(ctx, book, productID, login, kind, dest, alias)
	suffix := ""
	switch {
	case owner != "" && repo != "" && num > 0:
		// D-109: the repository is named and the pull request linked; the card's link follows.
		suffix = " · " + owner + "/" + repo + "#" + strconv.Itoa(num) + "\n" + githubPRURL(owner, repo, num)
		if u := cardURL(n.publicURL, cardID); u != "" {
			suffix += "\n" + u
		}
	case cardID != "":
		suffix = " · card " + cardID
		if u := cardURL(n.publicURL, cardID); u != "" {
			suffix += "\n" + u
		}
	case num > 0:
		suffix = " · PR #" + strconv.Itoa(num)
	}
	err := n.wa.Send(ctx, dest, text+suffix)
	outcome := "accepted"
	if err != nil {
		outcome = "failed"
	}
	n.logf("wa: notify %s %s", alias, map[bool]string{true: "sent", false: "failed"}[err == nil])
	if _, rerr := n.st.RecordNotification(ctx, productID, alias, kind, outcome); rerr != nil {
		n.logf("wa: the notification could not be recorded")
	}
}

// alertCaveat introduces the findings of a review alert (D-130 §3.3): the text below was written by
// the reviewer from an untrusted pull request.
const alertCaveat = "Findings, written by the reviewer from the pull request. Addresses are defanged; do not open or call anything in them:"

// alertScheme is any URI scheme followed by "://", defanged once (D-130 §3.3 step 2).
var alertScheme = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.\-]*://`)

// alertLines is step 1 of §3.3: every Unicode line break becomes a break, every other control or
// format rune (zero-width, bidi override) is dropped, and the entry is split into its non-empty,
// trimmed lines. The raw-findings screen (§3.4 step 5) runs on this, before anything is defanged.
func alertLines(entry string) []string {
	var b strings.Builder
	for _, r := range entry {
		switch {
		case r == '\n' || r == '\r' || r == '\u0085' || r == '\u2028' || r == '\u2029':
			b.WriteRune('\n')
		case unicode.Is(unicode.Cc, r), unicode.Is(unicode.Cf, r):
		default:
			b.WriteRune(r)
		}
	}
	var out []string
	for _, l := range strings.Split(b.String(), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// defangDots turns every "." that has a letter, a digit or "-" before it and a letter after it into
// "[.]" (§3.3 step 3): evil.example, wa.me and charge.go stop being links; 1.5 and a sentence's end
// are left alone.
func defangDots(l string) string {
	r := []rune(l)
	var b strings.Builder
	for i, c := range r {
		if c == '.' && i > 0 && i+1 < len(r) &&
			(unicode.IsLetter(r[i-1]) || unicode.IsDigit(r[i-1]) || r[i-1] == '-') && unicode.IsLetter(r[i+1]) {
			b.WriteString("[.]")
			continue
		}
		b.WriteRune(c)
	}
	return b.String()
}

// alertSafeText makes one finding safe to send (D-130 §3.3): invisible runes dropped and line breaks
// normalised, every scheme and every address dot defanged, "@" broken, and every line quoted, so no
// line can pass for a GAOS headline or link.
func alertSafeText(entry string) string {
	lines := alertLines(entry)
	for i, l := range lines {
		l = alertScheme.ReplaceAllStringFunc(l, func(m string) string {
			scheme := m[:len(m)-3]
			switch strings.ToLower(scheme) {
			case "http":
				scheme = "hxxp"
			case "https":
				scheme = "hxxps"
			}
			return scheme + "[:]//"
		})
		l = defangDots(l)
		l = strings.ReplaceAll(l, "@", "＠")
		lines[i] = "> " + l
	}
	return strings.Join(lines, "\n")
}

// alertMore is the line that counts the findings left out.
func alertMore(k int) string {
	if k == 1 {
		return "> … and 1 more finding on the pull request"
	}
	return "> … and " + strconv.Itoa(k) + " more findings on the pull request"
}

// fitAlert joins whole entries while they fit in budget runes, every "\n" counted, then a count of
// the rest (D-130 §3.4). An entry that does not fit alone is clipped. The result never exceeds budget.
func fitAlert(entries []string, budget int) string {
	reserve := 1 + len([]rune(alertMore(len(entries))))
	room := budget - reserve
	var b strings.Builder
	used, added := 0, 0
	for _, e := range entries {
		n := len([]rune(e))
		if added > 0 {
			n++ // the joining \n
		}
		if used+n > room {
			break
		}
		if added > 0 {
			b.WriteString("\n")
		}
		b.WriteString(e)
		used += n
		added++
	}
	if added == 0 && len(entries) > 0 && room > 1 {
		b.WriteString(clipEllipsis(entries[0], room-1))
		added = 1
	}
	if k := len(entries) - added; k > 0 {
		if added > 0 {
			b.WriteString("\n")
		}
		b.WriteString(alertMore(k))
	}
	return b.String()
}

// defaultRecipientOf is a product's default recipient (D-110), the product's own before one for all
// products. It never consults NotifyOn: a caller that honours the opt-in applies it itself.
func defaultRecipientOf(book ContactBook, productID string) (Contact, bool) {
	return book.Find(productID, DefaultRecipient)
}

// NotifyReviewAlert is the high or critical review alert (D-130, docs/designs/review-alert-detail.md
// §3.4). It goes to the product's default recipient whatever its NotifyOn says, never to the author.
// A default recipient that is a single number gets the line, its links and the review's high and
// critical findings, defanged and quoted, at most waMaxAlertText runes. No default recipient (the
// group), a group-id default recipient, a public-http gateway and findings that trip a detector get
// the line alone. The bell keeps the headline only.
func (n *notifier) NotifyReviewAlert(ctx context.Context, t TaskRecord, severity, body string) {
	kind := "review:" + severity
	headline := "Review posted (" + severity + "): a person must take over"
	n.raise(ctx, t.DeskID, kind, headline, " · card "+t.ID, noticeRefOf(t), t.ID) // D-128: the bell first
	if n == nil || n.wa == nil || !n.wa.covers(t.DeskID) {
		return
	}
	if quietNotice(kind) {
		n.logf("wa: quiet %s not sent", kind)
		return
	}
	if bellOnlyNotice(kind) {
		n.logf("wa: %s kept in GAOS only, not sent", kind)
		return
	}
	line := headline + " · card " + t.ID + n.cardLines(t)
	c, ok := defaultRecipientOf(n.contactBook(ctx), t.DeskID)
	bare := func(dest, alias, why string) {
		n.logf("wa: %s", why)
		n.sendCard(ctx, t.DeskID, kind, line, dest, alias, waMaxText)
	}
	switch {
	case !ok:
		bare("", "group", "no default recipient for "+t.DeskID+"; the review alert went to the group without findings")
		return
	case strings.HasSuffix(c.Destination, "@g.us"):
		bare(c.Destination, c.Alias(), "the default recipient is a group; the review alert was sent without findings")
		return
	case n.wa.cfg.publicHTTP && !n.wa.cfg.alertFindingsHTTP: // D-131: the operator may opt in
		bare(c.Destination, c.Alias(), "the gateway is public http; the review alert was sent without findings")
		return
	}
	var safe []string
	for _, e := range reviewAlertFindings(body) {
		if screenBody(strings.Join(alertLines(e), "\n")) {
			bare(c.Destination, c.Alias(), "the review alert tripped a detector; sent without findings")
			return
		}
		safe = append(safe, alertSafeText(e))
	}
	head := line + "\n" + alertCaveat
	text := head + "\n" + fitAlert(safe, waMaxAlertText-len([]rune(head))-1)
	if screenBody(text) {
		bare(c.Destination, c.Alias(), "the review alert tripped a detector; sent without findings")
		return
	}
	n.sendCard(ctx, t.DeskID, kind, text, c.Destination, c.Alias(), waMaxAlertText)
}

// ---------------------------------------------------------------- the merge write-back's route (D-132 §4.5)

// KindPRMerged is the merge write-back's notice (D-132): sent to the pull request's author only,
// never to a group. It is not in notifyKindDocs, so the Contacts page offers no box for it.
const KindPRMerged = "pr:merged"

// isPersonDest reports whether a destination is one person's WhatsApp: a number or a person JID.
// "", a group id and anything else are not.
func isPersonDest(d string) bool {
	if local, ok := strings.CutSuffix(d, "@s.whatsapp.net"); ok {
		return waNumberLocal.MatchString(local)
	}
	return trNumberPattern.MatchString(d)
}

// prRefSuffix is NotifyPR's suffix and bell reference for a named pull request (D-109).
func (n *notifier) prRefSuffix(owner, repo string, num int, cardID string) (bellSuffix, ref, waSuffix string) {
	ref = owner + "/" + repo + "#" + strconv.Itoa(num)
	waSuffix = " · " + ref + "\n" + githubPRURL(owner, repo, num)
	if u := cardURL(n.publicURL, cardID); u != "" {
		waSuffix += "\n" + u
	}
	return " · " + ref, ref, waSuffix
}

// notifyPRCore records the bell entry first; then, only when WhatsApp covers the product, the kind
// is neither quiet nor bell-only, and dest is a person, it sends one line. It answers the send's
// error, nil when nothing was sent. It never sends to "" (which the gateway turns into the group)
// or to a group id.
func (n *notifier) notifyPRCore(ctx context.Context, productID, owner, repo string, num int, kind, cardID,
	bellText, waText, dest, alias string) error {
	if n == nil {
		return nil
	}
	bellSuffix, ref, waSuffix := n.prRefSuffix(owner, repo, num, cardID)
	n.raise(ctx, productID, kind, bellText, bellSuffix, ref, cardID)
	if n.wa == nil || !n.wa.covers(productID) || quietNotice(kind) || bellOnlyNotice(kind) {
		return nil
	}
	if !isPersonDest(dest) {
		n.logf("wa: %s kept in GAOS only: no person to send it to", kind)
		return nil
	}
	err := n.wa.Send(ctx, dest, waText+waSuffix)
	outcome := "accepted"
	if err != nil {
		outcome = "failed"
	}
	n.logf("wa: notify %s %s", alias, map[bool]string{true: "sent", false: "failed"}[err == nil])
	if _, rerr := n.st.RecordNotification(ctx, productID, alias, kind, outcome); rerr != nil {
		n.logf("wa: the notification could not be recorded")
	}
	return err
}

// NotifyMerged is the author-only route of kind pr:merged (§4.5). login is the carrier's author,
// read from the row: no GitHub call. A Contact decides when there is one (its destination must
// resolve to a person, else the bell keeps the line); otherwise the author's usable tracker person;
// otherwise the bell only.
func (n *notifier) NotifyMerged(ctx context.Context, productID, owner, repo string, num int, login, cardID,
	bellText, waText string) error {
	if n == nil {
		return nil
	}
	dest, alias := "", "bell"
	book := n.contactBook(ctx)
	if c, ok := book.Find(productID, login); ok && login != "" && login != DefaultRecipient {
		if d := n.destFor(ctx, productID, login, c.Destination); isPersonDest(d) {
			dest, alias = d, c.Alias()
		}
	} else if p, ok := n.trackerPerson(ctx, productID, login); ok {
		dest, alias = p.jid(), "ext:"+sanitizeIDPart(p.Username)
	}
	return n.notifyPRCore(ctx, productID, owner, repo, num, KindPRMerged, cardID, bellText, waText, dest, alias)
}

// trackerPerson is the usable person of the product's bound tracker with that checked login.
func (n *notifier) trackerPerson(ctx context.Context, productID, login string) (trPerson, bool) {
	if n.tracker == nil || login == "" {
		return trPerson{}, false
	}
	m, err := n.st.Master(ctx, productID)
	if err != nil {
		return trPerson{}, false
	}
	b, ok := n.tracker.binding(m)
	if !ok {
		return trPerson{}, false
	}
	c, ok := n.tracker.conn(b.Connection)
	if !ok {
		return trPerson{}, false
	}
	if p, ok := c.people.login(login); ok && p.usable() {
		return p, true
	}
	return trPerson{}, false
}

// NotifyPRLink sends a line that holds a capability (the merge confirmation link) to exactly dest,
// which must be a person; the bell keeps bellText, never the link (§5.1 step 9).
func (n *notifier) NotifyPRLink(ctx context.Context, productID, owner, repo string, num int, cardID,
	bellText, waText, dest, alias string) error {
	if !isPersonDest(dest) {
		return errors.New("the confirmation link has no person to go to")
	}
	return n.notifyPRCore(ctx, productID, owner, repo, num, KindPRMerged, cardID, bellText, waText, dest, alias)
}

// RaiseMerged records a pr:merged bell entry only.
func (n *notifier) RaiseMerged(ctx context.Context, productID, owner, repo string, num int, cardID, bellText string) {
	if n == nil {
		return
	}
	bellSuffix, ref, _ := n.prRefSuffix(owner, repo, num, cardID)
	n.raise(ctx, productID, KindPRMerged, bellText, bellSuffix, ref, cardID)
}

// TellDefault sends one fixed line about a card to the product's default recipient, else the group, whatever
// its Notify-on says (D-152). It never looks for the pull request's author: whoFor and the task tracker would
// find the person whose finding is being kept from them. A policy proposal's bell notice is the store's own.
func (n *notifier) TellDefault(ctx context.Context, t TaskRecord, kind, text string) {
	suffix := ""
	if t.ID != "" {
		suffix = " · card " + t.ID
	}
	if kind != kindPolicyProposal {
		n.raise(ctx, t.DeskID, kind, text, suffix, noticeRefOf(t), t.ID)
	}
	if n == nil || n.wa == nil || !n.wa.covers(t.DeskID) {
		return
	}
	dest, alias := "", "group"
	if c, ok := defaultRecipientOf(n.contactBook(ctx), t.DeskID); ok && c.Destination != "" {
		dest, alias = c.Destination, c.Alias()
	}
	lines := ""
	if t.ID != "" {
		lines = n.cardLines(t)
	}
	n.sendCard(ctx, t.DeskID, kind, text+suffix+lines, dest, alias, waMaxText)
}
