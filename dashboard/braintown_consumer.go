package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The Brain Town consumer client (D-087, docs/designs/gaos-brain-town-consumer.md).
//
// Brain Town already receives the GitHub webhook and already turns it into
// `pr.opened` and `pr.merged` town events. Its public stream is masked on
// purpose -- a hidden product appears under its alias and every title is
// removed -- so GAOS cannot act on a pull request from it.
//
// The consumer path is the middle ground: a scoped, revocable machine token
// that reads the *stored* envelope, so GAOS learns the repository's real name
// and the pull request's title, and nothing else. Brain Town's side of the
// contract is its docs/integrations/gaos-consumer.md.
//
// Three rules shape everything below:
//
//   - Nothing here blocks a GAOS action. The reader runs on its own goroutine
//     and hands events over through a bounded channel.
//   - The repository GAOS acts on is the *product's*, never the event's. The
//     reader only uses the frame to find a product.
//   - Every credential is a file, mode 600, named by an environment variable.

const (
	// btConsumerTokenPrefix marks a Brain Town *reader* credential. It is
	// distinct from bt_live_ (an input credential) and from gaos_ (GAOS's own),
	// so one can never be presented as another.
	btConsumerTokenPrefix = "bt_c_"

	// btConsumerFrameMax bounds one SSE frame. The outbound feed bounds its
	// wire at 4 KiB (btBodyLimit); a reader that accepted an unbounded frame
	// would let one hostile delivery exhaust the dashboard's memory.
	btConsumerFrameMax = 4 << 10

	// btConsumerTitleMax bounds the pull request's title, which is
	// attacker-authored text and ends up in a task title.
	btConsumerTitleMax = 200

	// btConsumerFieldMax bounds the owner and the repository name.
	btConsumerFieldMax = 200

	// btConsumerQueue is the hand-over channel's capacity.
	btConsumerQueue = 256

	// btConsumerHeartbeatWait is the watchdog: three times the 15 s heartbeat
	// Brain Town sends. A connection that stops delivering heartbeats while
	// the socket stays open is a half-open connection, and only a deadline
	// notices it.
	btConsumerHeartbeatWait = 45 * time.Second

	// btConsumerConnectTimeout bounds the connect, not the stream. A timeout
	// that fits a POST would tear the stream down every few seconds.
	btConsumerConnectTimeout = 10 * time.Second

	// btConsumerReadTimeout bounds one read of the stream. It is the same
	// watchdog expressed on the socket.
	btConsumerReadTimeout = btConsumerHeartbeatWait

	// btConsumerRepoTTL is how long the reader's copy of the products'
	// repository list is reused before it is read again.
	btConsumerRepoTTL = 30 * time.Second

	// btConsumerDegradeAt is how many consecutive failures before the reader
	// holds at the longest wait, so a server that accepts and immediately
	// closes cannot make GAOS hammer it.
	btConsumerDegradeAt = 4
)

// btConsumerWaits are the waits before the 2nd, 3rd and 4th attempt. After
// the fourth failure the reader holds at the last one.
var btConsumerWaits = []time.Duration{time.Second, 5 * time.Second, 30 * time.Second}

// PREvent is one pull-request event the reader accepted.
//
// It is deliberately small: the reader's job is to route, not to interpret.
// The pull request's diff, body and author are not here -- Brain Town never
// stored them -- and the GitHub client fetches what the agents need.
type PREvent struct {
	Kind     string // the source kind, from the frame's "source"
	Type     string // "pr.opened", "pr.merged"
	EventID  string // the town's event id (gh-<delivery id>)
	Seq      int64  // the town's sequence number
	Org      string // the owner login
	Repo     string // the bare repository name
	PRNumber int    // the pull request number
	Title    string // the pull request's title
	Draft    bool   // the pull request is a draft
	Label    string // the label a pr.labeled event names, kept only when ailabels.go lists it
	Commit   string // a staging deploy's commit sha (type "staging.deployed")
	At       time.Time
	// Gen is the reader session the event was read in. An event of an older
	// generation than the one Drain was told to discard below is dropped: its
	// session ended on a retry and the reconnect replays it (design §3.2).
	Gen int64
	// MergeChecked is set by the flow when GitHub confirmed a pr.merged (D-102):
	// only then may the merge close a review defect. Never read from the town.
	MergeChecked bool
	// ProjectID is a GitLab frame's project id (D-114): the flow checks it
	// against the entry's pinned id before it plans anything. 0 for GitHub.
	ProjectID int64
	// QA is the D-116 classification in a repository with an automation directory:
	// set by prFlow from the changed files at open and again at merge, never stored.
	QA qaKind
	// ReviewerRole is the reviewer role classifyReviewerRole chose from the changed files (D-135):
	// set by prFlow at open, never stored and never read from the town, like MergeChecked. prCardsFor
	// accepts only one of the three classified roles and plans the legacy reviewer otherwise.
	ReviewerRole string
	// NoReview: the merged pull request is a stranger's or a fork's, so no review is planned at
	// merge (D-149). Set by prFlow, never stored and never read from the town.
	NoReview bool
	// Asked: a person asked for this review (Review now, D-165), so a repository whose AI review is off gets
	// it. Set by reviewNow, never stored and never read from the town.
	Asked bool
	// Size is what prFlow measured (D-168). Never read from the town.
	Size prSize
}

// isMarker reports a frame the reader filtered or skipped: it carries only its
// sequence number, so Drain advances the cursor past it in order.
func (e PREvent) isMarker() bool { return e.Type == "" }

// Key is the flow's de-duplication key. The flow owns the set; the card
// carries the key, so a restart rebuilds it from the graph.
func (e PREvent) Key(role string) string {
	if e.Commit != "" && e.PRNumber == 0 {
		return e.Org + "/" + e.Repo + "@" + e.Commit + ":" + role
	}
	return e.Org + "/" + e.Repo + "#" + strconv.Itoa(e.PRNumber) + ":" + role
}

// btConsumerConfig is the reader's configuration. An unusable setting leaves
// the reader off with a reason; it never stops GAOS.
type btConsumerConfig struct {
	enabled bool
	url     *url.URL
	token   string
	cursor  string
	types   map[string]bool
	kinds   map[string]bool
	why     string // non-empty: enabled was asked for but the reader is unusable
}

// btConsumerDefaultTypes are the town event types read when
// BRAIN_TOWN_CONSUMER_TYPES is empty; pr.reviewed drives the revision loop
// (D-112), pr.labeled a requested re-review (D-158).
var btConsumerDefaultTypes = []string{"pr.opened", "pr.merged", "pr.reviewed", "pr.labeled"}

// btConsumerFromEnv reads the six settings.
func btConsumerFromEnv(api *apiConfig) btConsumerConfig {
	c := btConsumerConfig{types: map[string]bool{}, kinds: map[string]bool{}}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("BRAIN_TOWN_CONSUMER_ENABLED"))) {
	case "true", "1":
		c.enabled = true
	default:
		return c
	}
	raw := strings.TrimSpace(os.Getenv("BRAIN_TOWN_CONSUMER_URL"))
	u, why := validConsumerURL(raw)
	if why != "" {
		c.why = why
		return c
	}
	c.url = u

	tokenPath := strings.TrimSpace(os.Getenv("BRAIN_TOWN_CONSUMER_TOKEN_FILE"))
	if tokenPath == "" {
		c.why = "BRAIN_TOWN_CONSUMER_TOKEN_FILE is not set"
		return c
	}
	tok, why := readConsumerToken(tokenPath, api)
	if why != "" {
		c.why = why
		return c
	}
	c.token = tok

	c.cursor = strings.TrimSpace(os.Getenv("BRAIN_TOWN_CONSUMER_CURSOR_FILE"))
	if c.cursor == "" {
		c.why = "BRAIN_TOWN_CONSUMER_CURSOR_FILE is not set"
		return c
	}
	for _, v := range splitList(os.Getenv("BRAIN_TOWN_CONSUMER_TYPES"), btConsumerDefaultTypes...) {
		c.types[v] = true
	}
	for _, v := range splitList(os.Getenv("BRAIN_TOWN_CONSUMER_KINDS"), "github") {
		c.kinds[v] = true
	}
	return c
}

// splitList reads a comma-separated setting, falling back to the defaults
// when it is empty.
func splitList(raw string, defaults ...string) []string {
	var out []string
	for _, v := range strings.Split(raw, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		out = defaults
	}
	return out
}

// validConsumerURL is the reader's URL rule. It is stricter than the outbound
// feed's: the reader's host is named by the setting, so there is no allow-list
// to build -- but a bare IP, a loopback address or a private range must never
// receive GAOS's bearer, and the base address carries no path, because the
// reader appends one.
func validConsumerURL(raw string) (*url.URL, string) {
	const label = "BRAIN_TOWN_CONSUMER_URL"
	if raw == "" {
		return nil, label + " is not set"
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Host == "":
		return nil, label + " is not a URL"
	case u.User != nil:
		return nil, label + " may not carry credentials"
	case u.RawQuery != "" || u.Fragment != "":
		return nil, label + " is a base address, with no query or fragment"
	case u.Path != "" && u.Path != "/":
		return nil, label + " is a base address, with no path"
	case u.Scheme != "https":
		return nil, label + " is https only"
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		return nil, label + " names an address, not a host name"
	}
	if strings.EqualFold(host, "localhost") {
		return nil, label + " names a loopback host"
	}
	return u, ""
}

// readConsumerToken reads the reader's token.
//
// The rules are the strict ones, not the loose ones: a token file others can
// read is refused outright (readTokenPathStrict's rule, BR-52), and the token
// must be a *reader* credential. A bt_live_ token is Brain Town's input
// credential and a gaos_ token is GAOS's own; a reader must hold neither.
//
// The file's path is never logged. The reason says what is wrong with the
// file, not where the file is.
func readConsumerToken(path string, api *apiConfig) (string, string) {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return "", "the consumer token file cannot be read"
	}
	if st.Mode().Perm()&0o077 != 0 {
		return "", "the consumer token file is readable by group or others; it must be mode 0600"
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", "the consumer token file cannot be read"
	}
	tok := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	if len(tok) < 16 || len(tok) > 256 {
		return "", "the consumer token file holds no token of 16 to 256 characters"
	}
	for _, r := range tok {
		if r > 127 || !isPrintableASCII(r) || r == ' ' {
			return "", "the consumer token file holds no printable token"
		}
	}
	switch {
	case strings.HasPrefix(tok, btConsumerTokenPrefix):
	case strings.HasPrefix(tok, "bt_live_"):
		return "", "the token is a Brain Town *input* credential; a reader must hold its own"
	case strings.HasPrefix(tok, apiTokenPrefix):
		return "", "the token is a GAOS credential; a reader must hold Brain Town's"
	default:
		return "", "the token is not a Brain Town consumer token (it must start with " + btConsumerTokenPrefix + ")"
	}
	if api != nil && api.holdsToken(tok) {
		return "", "the token is a GAOS credential; a reader must hold Brain Town's"
	}
	return tok, ""
}

func isPrintableASCII(r rune) bool {
	return r >= 0x21 && r <= 0x7e
}

// btConsumer is the reader.
type btConsumer struct {
	cfg  btConsumerConfig
	st   Store
	hc   *http.Client
	logf func(string, ...any)

	out chan PREvent

	mu         sync.Mutex
	last       int64
	frames     int64
	skipped    int64
	reconnects int64
	lastAt     time.Time
	lastErr    string

	reposMu sync.Mutex
	reposAt time.Time
	repos   map[string]bool

	// The session's generation and its cancel (design §3.2): Drain ends a
	// session through restart, and drops what the old session queued.
	gen, discardBelow int64
	cancelSession     context.CancelFunc
	// retries counts flowRetry per sequence number, across sessions.
	retries map[int64]int
	// saved is the last cursor written; gaveUp the last seq skipped after the
	// retry bound; cursorErr why the last write failed ("" when it did not).
	saved, gaveUp int64
	cursorErr     string
}

// btRetryWaits is the backoff before each retry of one event; after the last,
// the event is skipped (design §3.2).
var btRetryWaits = []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, 80 * time.Second}

// newBTConsumer builds the reader. A nil reader means the setting is off.
func newBTConsumer(cfg btConsumerConfig, st Store) *btConsumer {
	c := &btConsumer{cfg: cfg, st: st, logf: log.Printf, out: make(chan PREvent, btConsumerQueue), retries: map[int64]int{}}
	base := ""
	if cfg.url != nil {
		base = cfg.url.String()
	}
	c.hc = &http.Client{
		Timeout: 0, // a stream has no whole-request deadline; the watchdog is the deadline
		// D-107: one record per request, at the stream's headers.
		Transport: trafficWrap("brain-town-reader", base, &http.Transport{
			DialContext:           (&net.Dialer{Timeout: btConsumerConnectTimeout}).DialContext,
			ResponseHeaderTimeout: btConsumerConnectTimeout,
			DisableCompression:    true,
		}),
	}
	return c
}

// Status is the Integrations row. It never carries a token, a path, a scope or
// a cursor value.
func (c *btConsumer) Status() BrainTownRow {
	if c == nil {
		return BrainTownRow{State: "disabled"}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	state := "enabled"
	if !c.cfg.enabled {
		state = "disabled"
	} else if c.cfg.why != "" {
		state = "unusable: " + c.cfg.why
	}
	host := ""
	if c.cfg.url != nil {
		host = urlHost(c.cfg.url.String())
	}
	last := ""
	if !c.lastAt.IsZero() {
		last = strconv.FormatInt(c.last, 10) + " · " + pageTime(c.lastAt.Unix())
	}
	cursor := "not saved"
	if c.cursorErr == "" && c.saved > 0 {
		cursor = "saved " + strconv.FormatInt(c.saved, 10)
	}
	if c.gaveUp > 0 {
		cursor += " · gave up " + strconv.FormatInt(c.gaveUp, 10)
	}
	return BrainTownRow{State: state, Host: host, Queue: len(c.out),
		Last: last, Failed: int(c.skipped), Dropped: 0, Sent: int(c.frames), Failing: c.lastErr != "", Cursor: cursor}
}

// Run is the reader loop. It never returns until the context is done.
func (c *btConsumer) Run(ctx context.Context) {
	if c == nil || !c.cfg.enabled || c.cfg.why != "" {
		return
	}
	attempt := 0
	for ctx.Err() == nil {
		wait, ok := c.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if !ok {
			attempt++
			c.mu.Lock()
			c.reconnects++
			c.mu.Unlock()
			if attempt >= btConsumerDegradeAt {
				wait = btConsumerWaits[len(btConsumerWaits)-1]
			} else {
				wait = btConsumerWaits[min(attempt-1, len(btConsumerWaits)-1)]
			}
			c.logf("brain town: consumer stream ended, retrying in %s", wait)
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			continue
		}
		attempt = 0
	}
}

// session holds one connection. It returns false when the connection ended and
// the reader should reconnect.
func (c *btConsumer) session(parent context.Context) (time.Duration, bool) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	c.mu.Lock()
	c.cancelSession = cancel
	c.mu.Unlock()
	u := *c.cfg.url
	u.Path = strings.TrimSuffix(u.Path, "/") + "/consumer/events"
	if len(c.cfg.kinds) > 0 {
		q := u.Query()
		q.Set("kind", strings.Join(sortedKeys(c.cfg.kinds), ","))
		u.RawQuery = q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, false
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.token)
	req.Header.Set("Accept", "text/event-stream")
	if last := c.readCursor(); last > 0 {
		req.Header.Set("Last-Event-ID", strconv.FormatInt(last, 10))
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		c.setErr("unreachable")
		return 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		c.setErr("the stream answers " + strconv.Itoa(resp.StatusCode))
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			// A revoked token will not come back by itself, and the token file
			// is re-read on the next attempt, so a rotated token is picked up
			// without a restart.
			c.logf("brain town: consumer token refused (%d); the reader stops", resp.StatusCode)
			c.stop()
			return 0, false
		}
		return 0, false
	}
	c.setErr("")
	return c.pump(ctx, resp.Body)
}

// pump reads the stream. It returns false when the connection ended.
func (c *btConsumer) pump(ctx context.Context, body io.Reader) (time.Duration, bool) {
	reader := bufio.NewReaderSize(body, 4096)
	var (
		id    int64
		event string
		data  []string
		size  int
	)
	readFrame := func() bool {
		defer func() { data = data[:0]; size = 0; event = "" }()
		if len(data) == 0 {
			return true
		}
		raw := strings.Join(data, "\n")
		c.handle(raw, event, &id)
		return true
	}
	for {
		if ctx.Err() != nil {
			return 0, false
		}
		line, err := reader.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) {
				readFrame()
			}
			return 0, false
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			readFrame()
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue // a comment: the heartbeat. It is not data.
		}
		field, value := line, ""
		if i := strings.Index(line, ":"); i >= 0 {
			field, value = line[:i], strings.TrimPrefix(line[i+1:], " ")
		}
		switch field {
		case "data":
			size += len(value)
			if size > btConsumerFrameMax {
				c.skip("a frame over the size limit")
				data = data[:0]
				size = 0
				continue
			}
			data = append(data, value)
		case "event":
			event = value
		case "id":
			if n, err := strconv.ParseInt(value, 10, 64); err == nil {
				id = n
			}
		}
	}
}

// handle turns one frame into a PREvent and hands it over.
func (c *btConsumer) handle(raw, event string, id *int64) {
	var f struct {
		Seq        int64          `json:"seq"`
		ID         string         `json:"id"`
		Type       string         `json:"type"`
		Source     string         `json:"source"`
		ProductKey string         `json:"productKey"`
		OrgLogin   string         `json:"orgLogin"`
		Payload    map[string]any `json:"payload"`
	}
	if err := json.Unmarshal([]byte(raw), &f); err != nil {
		c.skip("a frame that is not JSON")
		c.marker(*id)
		return
	}
	seq := f.Seq
	if seq == 0 {
		seq = *id
	}
	if len(c.cfg.kinds) > 0 && !c.cfg.kinds[f.Source] {
		c.marker(seq)
		return
	}
	if len(c.cfg.types) > 0 && !c.cfg.types[f.Type] {
		c.marker(seq)
		return
	}
	if f.Source == forgeGitLab {
		c.handleGitLab(f.Type, f.ID, seq, f.Payload)
		return
	}
	org := trimField(f.OrgLogin, btConsumerFieldMax)
	repo := trimField(f.ProductKey, btConsumerFieldMax)
	if org == "" || repo == "" {
		c.skip("a frame with no owner or no repository")
		c.marker(seq)
		return
	}
	owned, known := c.ownsRepoKnown(org + "/" + repo)
	if known && !owned {
		c.skip("a repository GAOS does not own")
		c.marker(seq)
		return
	}
	// Unknown (the products could not be read): hand it over, and the flow's own
	// read answers flowRetry rather than the frame being acknowledged as unowned.
	ev := PREvent{
		Kind: f.Source, Type: f.Type, EventID: f.ID, Seq: seq,
		Org: org, Repo: repo, At: time.Now().UTC(),
	}
	if f.Payload != nil {
		ev.Title = cleanConsumerTitle(strField(f.Payload, "task", "title"))
		ev.PRNumber = int(numField(f.Payload, "data", "pr"))
		ev.Draft = boolField(f.Payload, "data", "draft")
		if l, ok := aiLabelOf(strField(f.Payload, "data", "label")); ok {
			ev.Label = l.Name
		}
		if at := strField(f.Payload, "at"); at != "" {
			if t, err := time.Parse(time.RFC3339, at); err == nil {
				ev.At = t.UTC()
			}
		}
	}
	c.hand(ev)
}

// handleGitLab is the GitLab edge (D-114, design §4.3). The repository comes
// from the frame's data.gitlab (host, full path, project id; Brain Town D1),
// never from orgLogin/productKey, and must be listed by a product on the one
// configured GitLab host. Of the rest of the frame only the type, the merge
// request's iid (data.pr), the draft flag and the time are read. When the
// products cannot be read the event is handed over and the flow answers
// flowRetry, as for GitHub: the full path names the repository, nothing is guessed.
func (c *btConsumer) handleGitLab(typ, id string, seq int64, payload map[string]any) {
	host := strings.ToLower(trimField(strField(payload, "data", "gitlab", "host"), btConsumerFieldMax))
	path := trimField(strField(payload, "data", "gitlab", "pathWithNamespace"), btConsumerFieldMax)
	pid := int64(numField(payload, "data", "gitlab", "projectId"))
	if host == "" || path == "" || pid <= 0 {
		c.skip("gitlab-frame-incomplete")
		c.marker(seq)
		return
	}
	entry := host + "/" + path
	ref, ok := parseRepo(entry)
	if !ok || ref.Forge != forgeGitLab {
		c.skip("not-owned")
		c.marker(seq)
		return
	}
	if owned, known := c.ownsRepoKnown(entry); known && !owned {
		c.skip("not-owned")
		c.marker(seq)
		return
	}
	i := strings.LastIndex(entry, "/")
	ev := PREvent{Kind: forgeGitLab, Type: typ, EventID: id, Seq: seq,
		Org: entry[:i], Repo: entry[i+1:], ProjectID: pid, At: time.Now().UTC()}
	ev.Title = cleanConsumerTitle(strField(payload, "task", "title"))
	ev.PRNumber = int(numField(payload, "data", "pr"))
	ev.Draft = boolField(payload, "data", "draft")
	if at := strField(payload, "at"); at != "" {
		if t, err := time.Parse(time.RFC3339, at); err == nil {
			ev.At = t.UTC()
		}
	}
	c.hand(ev)
}

// marker hands over a frame the reader did not pass on, so Drain -- the only
// cursor writer -- moves the cursor past it in order (design §3.2).
func (c *btConsumer) marker(seq int64) {
	if seq <= 0 {
		return
	}
	c.hand(PREvent{Seq: seq})
}

// hand puts one event on the channel. A full channel ends the session instead of
// dropping the frame: nothing queued is discarded, and the reconnect resumes
// after the saved cursor.
func (c *btConsumer) hand(ev PREvent) {
	c.mu.Lock()
	ev.Gen = c.gen
	c.mu.Unlock()
	select {
	case c.out <- ev:
		if ev.isMarker() {
			return
		}
		c.mu.Lock()
		c.frames++
		c.last = ev.Seq
		c.lastAt = ev.At
		c.mu.Unlock()
	default:
		c.skip("the hand-over channel was full; the session restarts")
		c.restart(false)
	}
}

// restart ends the current session. discard drops what the old session queued:
// Drain does that after a retry, so nothing behind the failed event is acked.
func (c *btConsumer) restart(discard bool) {
	c.mu.Lock()
	c.gen++
	if discard {
		c.discardBelow = c.gen
	}
	cancel := c.cancelSession
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Drain reads the hand-over channel and calls handle for each event. It is the
// only writer of the cursor (design §3.2): a marker or a flowDone moves it, in
// frame order; a flowRetry ends the session, drops what it queued and waits,
// and after the last wait the event is skipped so no event can stop the stream.
func (c *btConsumer) Drain(ctx context.Context, handle func(context.Context, PREvent) flowOutcome) {
	if c == nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-c.out:
			c.mu.Lock()
			stale := ev.Gen < c.discardBelow
			c.mu.Unlock()
			if stale {
				continue
			}
			if ev.isMarker() {
				c.writeCursor(ev.Seq)
				continue
			}
			if handle(ctx, ev) == flowDone {
				c.mu.Lock()
				delete(c.retries, ev.Seq)
				c.mu.Unlock()
				c.writeCursor(ev.Seq)
				continue
			}
			c.mu.Lock()
			c.retries[ev.Seq]++
			n := c.retries[ev.Seq]
			c.mu.Unlock()
			if n > len(btRetryWaits) {
				c.logf("brain town reader: gave up seq %d", ev.Seq)
				c.mu.Lock()
				delete(c.retries, ev.Seq)
				c.gaveUp = ev.Seq
				c.mu.Unlock()
				c.writeCursor(ev.Seq)
				continue
			}
			c.restart(true)
			select {
			case <-ctx.Done():
				return
			case <-time.After(btRetryWaits[n-1]):
			}
		}
	}
}

// ownsRepo reports whether a GAOS product declares this repository.
//
// The match is owner-qualified: the product's repositories are `owner/repo`
// pairs, so a repository of the same name under another owner does not match.
func (c *btConsumer) ownsRepo(pair string) bool {
	owned, _ := c.ownsRepoKnown(pair)
	return owned
}

// forgetRepos drops the ownership cache, so the next frame re-reads the products (D-127): a frame
// answered "not owned" from a stale cache is skipped for good.
func (c *btConsumer) forgetRepos() {
	c.reposMu.Lock()
	c.repos = nil
	c.reposMu.Unlock()
}

// ownsRepoKnown is ownsRepo plus whether the answer is known: a failed read of
// the products is not cached, and answers known=false (design §3.2).
func (c *btConsumer) ownsRepoKnown(pair string) (owned, known bool) {
	c.reposMu.Lock()
	defer c.reposMu.Unlock()
	if c.repos == nil || time.Since(c.reposAt) > btConsumerRepoTTL {
		masters, err := c.st.Masters(context.Background())
		if err != nil {
			return false, false
		}
		c.repos = map[string]bool{}
		for _, m := range masters {
			for _, r := range m.Repos {
				c.repos[strings.ToLower(strings.TrimSpace(r))] = true
			}
		}
		c.reposAt = time.Now()
	}
	return c.repos[strings.ToLower(pair)], true
}

// trimField caps a field and strips control characters.
func trimField(v string, max int) string {
	var sb strings.Builder
	n := 0
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			continue
		}
		sb.WriteRune(r)
		n++
		if n >= max {
			break
		}
	}
	return strings.TrimSpace(sb.String())
}

// cleanConsumerTitle caps the title and runs the egress secret detectors over
// it. A pull request's title is attacker-authored text and it ends up in a
// task title, which the outbound feed republishes.
func cleanConsumerTitle(v string) string {
	v = trimField(v, btConsumerTitleMax)
	if v == "" {
		return ""
	}
	for _, d := range detectors {
		if d.re.MatchString(v) {
			return ""
		}
	}
	return v
}

// readCursor reads the last sequence number the reader handed over.
func (c *btConsumer) readCursor() int64 {
	b, err := os.ReadFile(c.cfg.cursor)
	if err != nil {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// writeCursor records the last sequence number Drain acknowledged. It never
// moves backwards, and a failure is logged once per class (design §3.2).
func (c *btConsumer) writeCursor(seq int64) {
	c.mu.Lock()
	if seq <= c.saved {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	if c.cfg.cursor == "" {
		return
	}
	tmp := c.cfg.cursor + ".tmp"
	err := os.WriteFile(tmp, []byte(strconv.FormatInt(seq, 10)+"\n"), 0o600)
	if err == nil {
		err = os.Rename(tmp, c.cfg.cursor)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		class := "io"
		if errors.Is(err, os.ErrPermission) {
			class = "permission"
		}
		if c.cursorErr != class {
			c.logf("brain town reader: the cursor could not be saved: %s", class)
		}
		c.cursorErr = class
		return
	}
	c.cursorErr = ""
	c.saved = seq
}

func (c *btConsumer) skip(why string) {
	c.mu.Lock()
	c.skipped++
	c.mu.Unlock()
	c.logf("brain town: consumer skipped a frame: %s", why)
}

func (c *btConsumer) setErr(e string) {
	c.mu.Lock()
	c.lastErr = e
	c.mu.Unlock()
}

// stop marks the reader as finished, so a revoked token is not retried in a
// loop. The token file is re-read on the next attempt, so a rotated token is
// picked up without a restart.
func (c *btConsumer) stop() {
	c.mu.Lock()
	c.cfg.enabled = false
	c.mu.Unlock()
}

// strField reads a string from a nested map.
func strField(m map[string]any, path ...string) string {
	v := m
	for i, k := range path {
		if i == len(path)-1 {
			s, _ := v[k].(string)
			return s
		}
		next, ok := v[k].(map[string]any)
		if !ok {
			return ""
		}
		v = next
	}
	return ""
}

// numField reads a number from a nested map.
func numField(m map[string]any, path ...string) float64 {
	v := m
	for i, k := range path {
		if i == len(path)-1 {
			f, _ := v[k].(float64)
			return f
		}
		next, ok := v[k].(map[string]any)
		if !ok {
			return 0
		}
		v = next
	}
	return 0
}

// boolField reads a boolean from a nested map.
func boolField(m map[string]any, path ...string) bool {
	v := m
	for i, k := range path {
		if i == len(path)-1 {
			b, _ := v[k].(bool)
			return b
		}
		next, ok := v[k].(map[string]any)
		if !ok {
			return false
		}
		v = next
	}
	return false
}

var _ = fmt.Sprintf
