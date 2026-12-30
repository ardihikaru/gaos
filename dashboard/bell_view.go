package main

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// The bell's surface (D-128, docs/designs/notification-bell.md §3.6-3.8): the
// read mark, the bell fragment, the seen POST and the Notifications page.

const (
	noticePageMax   = 200
	noticeMarkAge   = 365 * 24 * time.Hour
	noticeDefaultIn = 24 * time.Hour // a browser with no valid mark sees the last day as unread
)

// noticeCookie is the read mark's name: __Host- prefixed whenever cookies are
// Secure, so no sibling host can set it.
func noticeCookie() string {
	if secureCookies() {
		return "__Host-gaos_notice_seen"
	}
	return "gaos_notice_seen"
}

// parseMark reads "<epoch>.<seq>". A negative or malformed value is not a mark.
func parseMark(v string) (epoch string, seq int, ok bool) {
	i := strings.LastIndexByte(v, '.')
	if i <= 0 {
		return "", 0, false
	}
	n, err := strconv.Atoi(v[i+1:])
	if err != nil || n < 0 {
		return "", 0, false
	}
	return v[:i], n, true
}

// noticeMark is the effective mark (§3.8), the highest notice seq and the
// stream's epoch. A missing, malformed or stale mark gets the default: the
// newest notice older than a day, so only the last day counts as unread.
func (s *server) noticeMark(r *http.Request) (mark, highest int, epoch string) {
	ctx := r.Context()
	_, highest, epoch, err := s.store.NoticesAfter(ctx, 0)
	if err != nil || highest == 0 {
		return 0, highest, epoch
	}
	if c, err := r.Cookie(noticeCookie()); err == nil {
		if e, seq, ok := parseMark(c.Value); ok && e == epoch && seq <= highest {
			return seq, highest, epoch
		}
	}
	ns, err := s.store.Notices(ctx, noticePageMax)
	if err != nil || len(ns) == 0 {
		return 0, highest, epoch
	}
	cut := time.Now().Add(-noticeDefaultIn).Unix()
	for _, n := range ns {
		if n.At > 0 && n.At < cut {
			return n.Seq, highest, epoch
		}
	}
	return ns[len(ns)-1].Seq - 1, highest, epoch
}

// unreadCount is the bell's number. Signed out it is zero and the store is not read.
func (s *server) unreadCount(r *http.Request) int {
	if !s.auth.signedIn(r) {
		return 0
	}
	mark, _, _ := s.noticeMark(r)
	n, _, _, err := s.store.NoticesAfter(r.Context(), mark)
	if err != nil {
		return 0
	}
	return n
}

// handleNoticesBell is GET /ui/notices/bell: the bell, by selector, for the live channel.
func (s *server) handleNoticesBell(w http.ResponseWriter, r *http.Request) {
	if !s.requireBO(w, r) {
		return
	}
	v, _ := s.newView(r)
	w.Header().Set("Cache-Control", "no-store")
	s.rend.Render(w, http.StatusOK, "bell-oob", v)
}

// handleNoticesSeen is POST /ui/notices/seen: the page was shown, so its
// notices are seen. The mark only moves forward and never past the newest.
func (s *server) handleNoticesSeen(w http.ResponseWriter, r *http.Request) {
	if !s.requireBO(w, r) {
		return
	}
	mark, highest, epoch := s.noticeMark(r)
	seq, err := strconv.Atoi(r.FormValue("seq"))
	if err != nil || seq < 0 {
		seq = 0
	}
	next := max(mark, min(seq, highest))
	http.SetCookie(w, &http.Cookie{
		Name: noticeCookie(), Value: epoch + "." + strconv.Itoa(next), Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secureCookies(), MaxAge: int(noticeMarkAge.Seconds()),
	})
	v, _ := s.newView(r)
	if n, _, _, err := s.store.NoticesAfter(r.Context(), next); err == nil {
		v.Unread = n
	}
	w.Header().Set("Cache-Control", "no-store")
	s.rend.Render(w, http.StatusOK, "bell-oob", v)
}

// expireNoticeMark is sign-out's half (§3.8): its own cookie, Secure when the
// name is __Host-, because a browser ignores a __Host- deletion without it.
func expireNoticeMark(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: noticeCookie(), Value: "", Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: secureCookies(), MaxAge: -1})
}

// NoticesView is the Notifications page.
type NoticesView struct {
	New         []NoticeRow // newer than the mark, newest first
	Earlier     []NoticeRow
	Total       int // every notice on the stream
	Shown       int
	Highest     int    // the newest seq on the page: what "seen" posts
	CanClear    bool   // a writing account, and something to clear (D-173)
	Emptied     bool   // no notice is listed, though some were raised
	LastCleared string // who cleared last, or ""
	Dropped     int    // notices not recorded today (repeats, the cap, a full queue, the store)
}

// NoticeRow is one notice as the page prints it.
type NoticeRow struct {
	Seq      int
	Product  string
	Kind     string
	Tone     string // fail | warn | info
	Text     string
	Ago      string // 12m, 5h, 3d
	At       string // RFC 3339, for the title and <time>
	CardHref string
	PRHref   string
	PRLabel  string
	Review   *ReviewAction // D-143: only on the newest notice of a dropped review
	Unread   bool          // newer than this browser's read mark: drawn with a dot
}

// noticeTone is how loud a notice kind is drawn.
func noticeTone(kind string) string {
	k := strings.ToLower(kind)
	switch {
	case k == noticeAIDropped:
		return "warn"
	case strings.Contains(k, "fail"), strings.Contains(k, "critical"), strings.Contains(k, "error"):
		return "fail"
	case strings.Contains(k, "high"), strings.Contains(k, "needs"), strings.Contains(k, "manual"), strings.Contains(k, "medium"), strings.Contains(k, "approval"):
		return "warn"
	}
	return "info"
}

// noticeAgo is how long ago, as the inbox prints a span.
func noticeAgo(at int64, now time.Time) string {
	if at <= 0 {
		return ""
	}
	d := now.Sub(time.Unix(at, 0))
	if d < time.Minute {
		return "now"
	}
	if d >= 48*time.Hour {
		return strconv.Itoa(int(d/(24*time.Hour))) + "d"
	}
	return relSpan(d)
}

// noticePR is the pull-request link of a ref "<entry>#<n>": only a parsed
// repository and a positive number get one, through prPageURL.
func noticePR(ref string) (href, label string) {
	i := strings.LastIndexByte(ref, '#')
	if i <= 0 {
		return "", ""
	}
	entry := ref[:i]
	n, err := strconv.Atoi(ref[i+1:])
	if err != nil || n <= 0 {
		return "", ""
	}
	if _, ok := parseRepo(entry); !ok {
		return "", ""
	}
	return prPageURL(entry, n), ref
}

// buildNotices fills the Notifications page. name resolves a product id to its
// name, falling back to the id.
func (s *server) buildNotices(r *http.Request, bo *BOView, name func(string) string) {
	bo.Title = "Notifications"
	bo.Sub = "Every line GAOS would send to WhatsApp — a failed check, a review that needs a person, a result that never came — kept here whether or not WhatsApp is on."
	v := &NoticesView{}
	bo.Notices = v
	ns, err := s.store.Notices(r.Context(), noticePageMax)
	if err != nil {
		return
	}
	mark, highest, _ := s.noticeMark(r)
	v.Total, _, _, _ = s.store.NoticesAfter(r.Context(), 0)
	v.Shown = len(ns)
	ss, _ := sessionOf(r)
	v.CanClear = v.Total > 0 && !ss.ReadOnly
	v.Emptied = v.Total == 0 && highest > 0
	if c, ok, err := s.store.LastNoticeClear(r.Context()); err == nil && ok {
		v.LastCleared = "Last clean-up " + pageTime(c.At) + " by " + c.By + ": " + noticesWord(c.Count) + " deleted."
	}
	if s.nt != nil {
		for _, d := range s.nt.guard.Dropped(time.Now()) {
			v.Dropped += d
		}
	}
	now := time.Now()
	// The desk reads the viewer's right to start a review from the session (D-184).
	desk, offered := s.newReviewDesk(r), map[string]bool{}
	for _, n := range ns {
		row := NoticeRow{Seq: n.Seq, Product: name(n.ProductID), Kind: n.Kind, Tone: noticeTone(n.Kind), Text: n.Text, Ago: noticeAgo(n.At, now)}
		if n.At > 0 {
			row.At = pageTime(n.At)
		}
		if n.Card != "" {
			row.CardHref = "c/" + url.PathEscape(n.Card)
		}
		row.PRHref, row.PRLabel = noticePR(n.Ref)
		if k := n.ProductID + " " + strings.ToLower(n.Ref); !offered[k] {
			if a := desk.notice(n); a != nil {
				offered[k] = true
				if a.CardHref != "" { // the row's own Card link
					row.CardHref = a.CardHref
				} else {
					row.Review = a
				}
			}
		}
		if n.Seq > v.Highest {
			v.Highest = n.Seq
		}
		if n.Seq > mark {
			row.Unread = true
			v.New = append(v.New, row)
		} else {
			v.Earlier = append(v.Earlier, row)
		}
	}
}
