package main

import (
	"context"
	"strconv"
	"strings"
)

// The notification service (D-088, docs/designs/gaos-pr-agent-flows.md §8.3-8.4).
//
// A finding that needs a person is sent as ONE line and the card's id, then at
// most two links (D-109): the pull request on GitHub and the card in GAOS. The
// findings stay on the card, and no code is pasted into a chat. The destination
// is the contact of the right account (the pull request's author for a review,
// the last committer for a failure), else the pinned group.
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
	if dest == "" {
		alias = "group"
	}
	err := n.wa.Send(ctx, dest, text+" · card "+t.ID+n.cardLines(t))
	outcome := "accepted"
	if err != nil {
		outcome = "failed"
	}
	n.logf("wa: notify %s %s", alias, map[bool]string{true: "sent", false: "failed"}[err == nil])
	if _, rerr := n.st.RecordNotification(ctx, t.DeskID, alias, kind, outcome); rerr != nil {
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
		if c, ok := book.Find(t.DeskID, DefaultRecipient); ok && notifyOnWants(c, kind) {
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
	err := n.wa.Send(ctx, dest, text+" · card "+t.ID+n.cardLines(t))
	outcome := "accepted"
	if err != nil {
		outcome = "failed"
	}
	n.logf("wa: notify %s %s", alias, map[bool]string{true: "sent", false: "failed"}[err == nil])
	if _, rerr := n.st.RecordNotification(ctx, t.DeskID, alias, kind, outcome); rerr != nil {
		n.logf("wa: the notification could not be recorded")
	}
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
