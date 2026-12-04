package main

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The notifier half of the bell (D-128, docs/designs/notification-bell.md §3.2-3.4).
//
// raise runs first in each of the notifier's three entry points, before any
// WhatsApp check. It cleans and screens the line, applies the guards, and hands
// the notice to a queue a single worker drains: a WhatsApp send never waits on
// the database. With no queue (every test literal) it writes directly.

const (
	noticeMaxRunes  = 300              // the whole stored text, suffix included
	noticeMaxRef    = 200              // ref and card, each
	noticeRepeatFor = 10 * time.Minute // the same notice within this window is a repeat
	noticeDailyCap  = 100              // per (product, notice kind) per UTC day
	noticeQueueCap  = 256
	noticeTimeout   = 10 * time.Second
	noticeDrainFor  = 2 * time.Second
	noticeWithheld  = "notice withheld: its text matched a secret detector"
)

// queuedNotice is one notice waiting for the worker.
type queuedNotice struct {
	productID string
	in        NoticeIn
}

// noticeGuard bounds bursts (§3.4). Its maps are made lazily, so the zero value
// in every &notifier{} literal works.
type noticeGuard struct {
	mu      sync.Mutex
	recent  map[string]time.Time // product|kind|text -> when it was last raised
	day     string               // the UTC date the counts belong to
	count   map[string]int       // product|kind -> notices raised today
	capped  map[string]bool      // product|kind -> its cap notice went out today
	dropped map[string]int       // reason (repeat|cap|queue|store) -> drops today
	logged  map[string]bool      // reason|product|kind -> its drop was logged today
}

// rollLocked starts a new UTC day. Caller holds g.mu.
func (g *noticeGuard) rollLocked(now time.Time) {
	day := now.UTC().Format("2006-01-02")
	if g.recent == nil {
		g.recent = map[string]time.Time{}
	}
	if g.day != day || g.count == nil {
		g.day = day
		g.count, g.capped, g.dropped, g.logged = map[string]int{}, map[string]bool{}, map[string]int{}, map[string]bool{}
	}
}

// Dropped is today's drop totals by reason, for the page's header.
func (g *noticeGuard) Dropped(now time.Time) map[string]int {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.rollLocked(now)
	out := make(map[string]int, len(g.dropped))
	for k, v := range g.dropped {
		out[k] = v
	}
	return out
}

var noticeURL = regexp.MustCompile(`https?://\S+`)

// cleanNotice is §3.3: the stored text of a caller's line. It returns the text
// and the ref, which a PR link found in the line fills when the caller had none.
func cleanNotice(text, suffix, ref string) (string, string, bool) {
	s := stripBR53(text)
	if ref == "" {
		for _, u := range prURLsIn(s) {
			if entry, n, ok := parsePRURL(u); ok {
				ref = entry + "#" + strconv.Itoa(n)
				break
			}
		}
	}
	s = noticeURL.ReplaceAllString(s, "")
	s = strings.Join(strings.Fields(s), " ")
	s = strings.TrimRight(s, " :,;-")
	withheld := false
	if screenBody(text) || screenBody(s) {
		s, withheld = noticeWithheld, true
	}
	suffix = stripBR53Keep(suffix)
	s = clipEllipsis(s, max(0, noticeMaxRunes-1-len([]rune(suffix))))
	return s + suffix, clipRunesN(ref, noticeMaxRef), withheld
}

// stripBR53Keep is stripBR53 without its trim: a suffix starts with a space.
func stripBR53Keep(s string) string {
	if s == "" {
		return ""
	}
	lead := ""
	if strings.HasPrefix(s, " ") {
		lead = " "
	}
	return lead + stripBR53(s)
}

func clipRunesN(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// noticeRefOf is the pull request a card is about: the key after the same
// planner remap cardLines applies, as owner/repo#n, else "".
func noticeRefOf(t TaskRecord) string {
	key := t.DedupKey
	if src, ok := plannerSourcePR(key); ok {
		key = src + ":automation-planner"
	}
	if owner, repo, num, ok := prKeyParts(key); ok {
		return owner + "/" + repo + "#" + strconv.Itoa(num)
	}
	return ""
}

// raise records one notice (§3.2). It never fails the delivery and never waits
// on the store when the queue is running.
func (n *notifier) raise(ctx context.Context, productID, kind, text, suffix, ref, card string) {
	if n == nil || n.st == nil || quietNotice(kind) {
		return
	}
	stored, ref, withheld := cleanNotice(text, suffix, ref)
	if withheld {
		n.logn("notice: withheld for %s", productID)
	}
	in := NoticeIn{Kind: kind, Text: stored, Ref: ref, Card: clipRunesN(card, noticeMaxRef)}
	now := time.Now()
	g := &n.guard
	g.mu.Lock()
	g.rollLocked(now)
	for k, at := range g.recent {
		if now.Sub(at) >= noticeRepeatFor {
			delete(g.recent, k)
		}
	}
	key := productID + "|" + kind + "|" + stored
	ck := productID + "|" + kind
	switch {
	case !g.recent[key].IsZero():
		n.dropLocked("repeat", productID, kind)
		g.mu.Unlock()
		return
	case g.count[ck] >= noticeDailyCap:
		n.dropLocked("cap", productID, kind)
		first := !g.capped[ck]
		g.capped[ck] = true
		g.mu.Unlock()
		if first {
			capText, _, _ := cleanNotice("more "+kind+" notices today were not recorded ("+strconv.Itoa(noticeDailyCap)+" a day)", "", "")
			n.enqueue(ctx, productID, NoticeIn{Kind: kind, Text: capText})
		}
		return
	}
	g.mu.Unlock()
	if !n.enqueue(ctx, productID, in) {
		return
	}
	g.mu.Lock()
	g.rollLocked(now)
	g.recent[key] = now
	g.count[ck]++
	g.mu.Unlock()
}

// enqueue hands a notice to the worker, or writes it when there is no worker.
// It reports whether the notice was accepted.
func (n *notifier) enqueue(ctx context.Context, productID string, in NoticeIn) bool {
	if n.noticeQ == nil {
		return n.store(ctx, productID, in)
	}
	select {
	case n.noticeQ <- queuedNotice{productID: productID, in: in}:
		return true
	default:
		n.drop("queue", productID, in.Kind)
		return false
	}
}

// store writes one notice with its own deadline.
func (n *notifier) store(ctx context.Context, productID string, in NoticeIn) bool {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), noticeTimeout)
	defer cancel()
	if _, err := n.st.RaiseNotice(c, productID, in); err != nil {
		class := "store"
		if errors.Is(err, ErrNotFound) {
			class = "unknown product"
		}
		n.logn("notice: not recorded (%s)", class)
		n.drop("store", productID, in.Kind)
		return false
	}
	return true
}

// runNotices drains the queue until ctx ends, then what is already queued for
// at most noticeDrainFor.
func (n *notifier) runNotices(ctx context.Context) {
	for {
		select {
		case q := <-n.noticeQ:
			n.store(ctx, q.productID, q.in)
		case <-ctx.Done():
			deadline := time.After(noticeDrainFor)
			for {
				select {
				case q := <-n.noticeQ:
					n.store(context.Background(), q.productID, q.in)
				case <-deadline:
					return
				default:
					return
				}
			}
		}
	}
}

func (n *notifier) drop(reason, productID, kind string) {
	n.guard.mu.Lock()
	defer n.guard.mu.Unlock()
	n.guard.rollLocked(time.Now())
	n.dropLocked(reason, productID, kind)
}

// dropLocked counts a drop and logs the first of its kind today. Caller holds guard.mu.
func (n *notifier) dropLocked(reason, productID, kind string) {
	g := &n.guard
	g.dropped[reason]++
	if k := reason + "|" + productID + "|" + kind; !g.logged[k] {
		g.logged[k] = true
		n.logn("notice: dropped (%s) for %s %s", reason, productID, kind)
	}
}

func (n *notifier) logn(f string, a ...any) {
	if n.logf != nil {
		n.logf(f, a...)
	}
}
