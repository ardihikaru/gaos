package main

// A task tracker as a product-bound third-party platform (D-104, D-118,
// docs/designs/task-tracker-contract.md).
//
// GAOS speaks one contract, gaos.tasktracker.v1.TaskTracker, which it publishes as
// pustaka/docs/downloads/task-tracker-v1.proto: ListPeople, GetTask and AddComment. Any tracker
// that implements it can be connected. The client is hand-written over net/http's HTTP/2 because
// the dashboard is stdlib-only: gRPC is a POST of one length-prefixed protobuf frame, answered by
// one frame and a grpc-status trailer.
//
// A connection is a profile folder the deployer installs under GAOS_TRACKERS_DIR (design §4):
// endpoint, ca.pem, credentials and products. The back office only chooses among them, so no admin
// can point GAOS at another host or make it send another file as a credential.
//
// The channel is TLS 1.3 to a pinned certificate, to the configured IP only. Plaintext h2c is
// allowed to a loopback address only, which is what the tests use.
//
// BR-63: a people directory lives in this process's memory. A number is never stored, logged,
// put in a packet, sent to Brain Town or written into an event.

import (
	"bufio"
	"bytes"
	"container/list"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	trPollTimeout    = 3 * time.Second  // a lookup on the GitHub poll path
	trCallTimeout    = 10 * time.Second // the directory and the write-back
	trMaxAnswer      = 1 << 20          // one answer, whole
	trRefreshEvery   = 15 * time.Minute
	trCheckFresh     = 30 * time.Minute
	trUncheckedFresh = 5 * time.Minute // an answer GAOS cannot read is asked again soon (§3.2)
	trCheckEntries   = 512
	trAuthLatch      = time.Hour
	trOpenAfter      = 3 // consecutive unavailable answers
	trBackoffFirst   = time.Minute
	trBackoffCap     = 30 * time.Minute
	trPageSize       = 100
	trMaxPages       = 20
	trCommentRunes   = 1500 // the contract's AddComment limit
	trCommentURLs    = 10
	trCommentCodes   = 20
	trRecentLookups  = 10 // the unchecked window the chip reads (§8)
	trMaxFile        = 64 << 10
	alertUnknownTask = "unknown-task-code"
)

// The contract (pustaka/docs/downloads/task-tracker-v1.proto). TC-1004 holds every value here to
// the proto file.
const (
	trService        = "gaos.tasktracker.v1.TaskTracker"
	trPathListPeople = "/" + trService + "/ListPeople"
	trPathGetTask    = "/" + trService + "/GetTask"
	trPathAddComment = "/" + trService + "/AddComment"
	// D-132: the merge write-back.
	trPathRecordMerge = "/" + trService + "/RecordMerge"

	fListPeopleReqPage     = 1 // int32
	fListPeopleReqPageSize = 2 // int32

	fPersonID             = 1 // string
	fPersonUsername       = 2 // string
	fPersonDisplayName    = 3 // string
	fPersonRole           = 4 // string
	fPersonGitHubLogin    = 5 // string
	fPersonGitHubVerified = 6 // bool
	fPersonWhatsApp       = 7 // string
	fPersonWhatsAppActive = 8 // bool

	fListPeopleRespPeople = 1 // repeated Person
	fListPeopleRespTotal  = 2 // int32

	fGetTaskReqCode  = 1 // string
	fGetTaskRespTask = 1 // Task

	fTaskCode        = 1 // string
	fTaskProductCode = 2 // string
	fTaskState       = 3 // TaskState
	fTaskQAPersonID  = 4 // string
	fTaskURL         = 5 // string (D-132)
	fTaskTitle       = 6 // string (D-132)
	fTaskAssignees   = 7 // repeated string (D-132)

	fRecordMergeReqCode    = 1 // string
	fRecordMergeReqProduct = 2 // string
	fRecordMergeReqPRURL   = 3 // string
	fRecordMergeReqPerson  = 4 // string
	fRecordMergeReqDevDone = 5 // bool
	fRecordMergeReqNonce   = 6 // string

	fRecordMergeRespOutcome = 1 // MergeOutcome
	fRecordMergeRespTask    = 2 // Task
	fRecordMergeRespReason  = 3 // string
	fRecordMergeRespLabel   = 4 // string
	fRecordMergeRespNonce   = 5 // string

	mergeOutcomeUnspecified  = 0
	mergeOutcomeRecorded     = 1
	mergeOutcomeAlready      = 2
	mergeOutcomeNeedsDevDone = 3
	mergeOutcomeRefused      = 4

	fAddCommentReqCode = 1 // string
	fAddCommentReqText = 2 // string

	taskStateUnspecified = 0
	taskStateActive      = 1
	taskStateArchived    = 2
	taskStateDeleted     = 3
)

// The error classes of a call. None carries the tracker's own message (grpc-message is never read).
var (
	errTrackerNotFound    = errors.New("tracker: not found")
	errTrackerAuth        = errors.New("tracker: the credential was refused")
	errTrackerInvalid     = errors.New("tracker: the request was refused as invalid")
	errTrackerUnavailable = errors.New("tracker: unavailable")
	errTrackerPaused      = errors.New("tracker: calls are paused after failures")
	errTrackerUnchecked   = errors.New("tracker: the answer named no task state GAOS knows")
	// D-132 §4.6: RecordMerge only. The tracker does not offer the method (or did not grant it), or
	// does not grant its development-done half.
	errTrackerNoMerge   = errors.New("tracker: RecordMerge is not offered to GAOS")
	errTrackerNoDevDone = errors.New("tracker: confirmations from GAOS are not granted")
)

// trErrorClass is a log- and page-safe name for an error.
func trErrorClass(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errTrackerNotFound):
		return "not-found"
	case errors.Is(err, errTrackerAuth):
		return "auth"
	case errors.Is(err, errTrackerInvalid):
		return "invalid"
	case errors.Is(err, errTrackerPaused):
		return "paused"
	case errors.Is(err, errTrackerUnchecked):
		return "unchecked"
	case errors.Is(err, errTrackerNoMerge):
		return "nomerge"
	case errors.Is(err, errTrackerNoDevDone):
		return "nodevdone"
	}
	return "unavailable"
}

// ---------------------------------------------------------------- profiles (§4.1)

// trProfileName is a profile folder's name.
var trProfileName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// trackerConfig is one profile's settings.
type trackerConfig struct {
	name     string
	addr     string // ip:port as written
	ip       net.IP
	port     string
	plain    bool // loopback without a CA: h2c, tests only
	pool     *x509.CertPool
	authPath string
	user     string
	pass     string
	products map[string]string // GAOS product id -> tracker code, or "*"
	off      string            // why it is off (an empty credential file)
	why      string            // non-empty: unusable
	// web is the tracker's web base from the optional web file (D-132 §4.7): task links are shown
	// only under it. webWhy is a fixed reason when the file is there but malformed; it never makes
	// the profile unusable and never echoes the file.
	web    *url.URL
	webWhy string
}

func (c trackerConfig) on() bool { return c.addr != "" && c.why == "" && c.off == "" }

// state is the profile's state as the Integrations view shows it.
func (c trackerConfig) state() string {
	switch {
	case c.why != "":
		return "unusable: " + c.why
	case c.off != "":
		return "off (" + c.off + ")"
	}
	return "on"
}

// readProfileFile reads one profile file: opened without following a link, then checked on the
// open descriptor (a regular file, no group or other bits), so nothing changes between the check
// and the read (§4.1). why names the file and the rule, never its content.
func readProfileFile(path string) (b []byte, why string) {
	name := filepath.Base(path)
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, name + " is a symbolic link"
		}
		if errors.Is(err, syscall.ENOENT) {
			return nil, name + " is missing"
		}
		return nil, name + " cannot be read"
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, name + " is not a regular file"
	}
	if st.Mode().Perm()&0o077 != 0 {
		return nil, name + " must be mode 600"
	}
	b, err = io.ReadAll(io.LimitReader(f, trMaxFile+1))
	if err != nil || len(b) > trMaxFile {
		return nil, name + " cannot be read"
	}
	return b, ""
}

// readTrackerAuth reads the credentials file: one line client-id:secret. An empty file answers
// ("", "", "") and means off.
func readTrackerAuth(path string) (user, pass, why string) {
	b, why := readProfileFile(path)
	if why != "" {
		return "", "", why
	}
	line := strings.TrimSpace(string(b))
	if line == "" {
		return "", "", ""
	}
	u, p, ok := strings.Cut(line, ":")
	if !ok || u == "" || p == "" || strings.ContainsAny(line, "\r\n") {
		return "", "", "credentials holds no client-id:secret line"
	}
	return u, p, ""
}

// parseTrackerProducts reads the products file: "<product-id> <code>" or "<product-id> *" per line.
func parseTrackerProducts(b []byte) (map[string]string, string) {
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for n := 1; sc.Scan(); n++ {
		line, _, _ := strings.Cut(sc.Text(), "#")
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if len(f) != 2 || (f[1] != "*" && !thirdPartyCodePattern.MatchString(f[1])) {
			return nil, fmt.Sprintf("products line %d is not <product-id> <code|*>", n)
		}
		out[f[0]] = f[1]
	}
	return out, ""
}

func fileMod(path string) time.Time {
	if st, err := os.Lstat(path); err == nil {
		return st.ModTime()
	}
	return time.Time{}
}

// loadTrackerProfile reads one profile folder.
func loadTrackerProfile(dir, name string) trackerConfig {
	c := trackerConfig{name: name, authPath: filepath.Join(dir, "credentials")}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		c.why = "the profile folder cannot be read"
		return c
	} else if st.Mode().Perm()&0o077 != 0 {
		c.why = "the profile folder must be mode 700"
		return c
	}
	b, why := readProfileFile(filepath.Join(dir, "endpoint"))
	if why != "" {
		c.why = why
		return c
	}
	c.addr = strings.TrimSpace(string(b))
	host, port, err := net.SplitHostPort(c.addr)
	if n, perr := strconv.Atoi(port); err != nil || perr != nil || n <= 0 || n > 65535 {
		c.why = "endpoint must be ip:port"
		return c
	}
	c.ip, c.port = net.ParseIP(host), port
	if c.ip == nil {
		c.why = "endpoint must be an IP literal, not a host name"
		return c
	}
	if pem, why := readProfileFile(filepath.Join(dir, "ca.pem")); why == "" {
		c.pool = x509.NewCertPool()
		if !c.pool.AppendCertsFromPEM(pem) {
			c.why = "ca.pem holds no PEM certificate"
			return c
		}
	} else if strings.HasSuffix(why, "is missing") && c.ip.IsLoopback() {
		c.plain = true
	} else if strings.HasSuffix(why, "is missing") {
		c.why = "a tracker is reached over TLS only: add ca.pem"
		return c
	} else {
		c.why = why
		return c
	}
	pb, why := readProfileFile(filepath.Join(dir, "products"))
	if why != "" {
		c.why = why
		return c
	}
	if c.products, why = parseTrackerProducts(pb); why != "" {
		c.why = why
		return c
	}
	c.web, c.webWhy = readTrackerWeb(filepath.Join(dir, "web"))
	u, p, why := readTrackerAuth(c.authPath)
	switch {
	case why != "":
		c.why = why
	case u == "":
		c.off = "credentials is empty"
	default:
		c.user, c.pass = u, p
	}
	return c
}

// trWebWhy is the one reason a web file is refused (D-132 §4.7): it names the rule, never the content.
const trWebWhy = "the web file is not an https base ending in /"

// readTrackerWeb reads the optional web file: one https://host[:port]/[path/] line. A missing file
// answers (nil, ""): no task links, nothing wrong.
func readTrackerWeb(path string) (*url.URL, string) {
	b, why := readProfileFile(path)
	if strings.HasSuffix(why, "is missing") {
		return nil, ""
	}
	if why != "" {
		return nil, trWebWhy
	}
	line := strings.TrimSpace(string(b))
	u, err := url.Parse(line)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		!strings.HasSuffix(u.Path, "/") || strings.ContainsAny(line, " \t\r\n") {
		return nil, trWebWhy
	}
	return u, ""
}

// trMaxTaskURL bounds a task link (D-132 §4.7).
const trMaxTaskURL = 300

// taskLink is raw when it lies under the web base: the same scheme and host, a path under the base's
// path, at most trMaxTaskURL bytes, no space or control character. Anything else answers "".
func (c trackerConfig) taskLink(raw string) string {
	if c.web == nil || raw == "" || len(raw) > trMaxTaskURL {
		return ""
	}
	for _, r := range raw {
		if r <= ' ' || r == 0x7f {
			return ""
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != c.web.Scheme || u.Host != c.web.Host || u.User != nil ||
		!strings.HasPrefix(u.Path, c.web.Path) {
		return ""
	}
	return raw
}

// loadTrackerProfiles reads every profile under dir, in name order. none is why there are none.
func loadTrackerProfiles(dir string, logf func(string, ...any)) (out []trackerConfig, none string) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, "GAOS_TRACKERS_DIR is not set"
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		logf("tracker: GAOS_TRACKERS_DIR cannot be read; no tracker is reachable")
		return nil, "GAOS_TRACKERS_DIR cannot be read"
	}
	for _, e := range ents {
		name := e.Name()
		switch {
		case !trProfileName.MatchString(name):
			logf("tracker: skipped %q: not a profile name", name)
			continue
		case e.Type()&os.ModeSymlink != 0:
			logf("tracker: skipped %s: a profile folder may not be a symbolic link", name)
			continue
		case !e.IsDir():
			logf("tracker: skipped %s: not a folder", name)
			continue
		}
		out = append(out, loadTrackerProfile(filepath.Join(dir, name), name))
	}
	if len(out) == 0 {
		return nil, "no profile under GAOS_TRACKERS_DIR"
	}
	return out, ""
}

// ---------------------------------------------------------------- the client (§6.2)

type trackerClient struct {
	cfg  trackerConfig
	hc   *http.Client
	base string
	now  func() time.Time

	mu        sync.Mutex
	user      string
	pass      string
	authOpen  bool
	authAt    time.Time
	authMod   time.Time
	credMod   time.Time // the credential file's time when user/pass were loaded
	fails     int
	backoff   time.Duration
	openUntil time.Time
	last      string // the last failure's class

	// D-132 §4.6: RecordMerge's own pause. callMerge never feeds the breaker above, so a tracker that
	// refuses or lacks the method cannot switch off the directory, the code checks or the comments.
	mergeMu         sync.Mutex
	mergePauseUntil time.Time
	mergePauseWhy   string
	mergeBackoff    time.Duration
	devDoneOffUntil time.Time
}

// newTrackerClient builds the client; nil when the profile is off or unusable.
func newTrackerClient(cfg trackerConfig) *trackerClient {
	if !cfg.on() {
		return nil
	}
	want := net.JoinHostPort(cfg.ip.String(), cfg.port)
	d := &net.Dialer{Timeout: trCallTimeout}
	tr := &http.Transport{
		// Only the configured address is ever dialled.
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil || !net.ParseIP(host).Equal(cfg.ip) || port != cfg.port {
				return nil, errors.New("tracker: refused to dial an address other than the configured one")
			}
			return d.DialContext(ctx, network, want)
		},
		MaxResponseHeaderBytes: 64 << 10,
	}
	var p http.Protocols
	scheme := "https"
	if cfg.plain {
		p.SetUnencryptedHTTP2(true)
		scheme = "http"
	} else {
		p.SetHTTP2(true)
		tr.TLSClientConfig = &tls.Config{RootCAs: cfg.pool, ServerName: cfg.ip.String(), MinVersion: tls.VersionTLS13}
	}
	tr.Protocols = &p
	return &trackerClient{cfg: cfg, base: scheme + "://" + want, now: time.Now, user: cfg.user, pass: cfg.pass,
		credMod: fileMod(cfg.authPath),
		hc: &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("tracker: redirects are refused")
		}}}
}

// allow is the circuit breaker (§3.2): closed, or open on auth until the credential file
// changes or an hour passes, or open on unavailability for the backoff.
func (c *trackerClient) allow() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if !c.authClearLocked(now) {
		return false
	}
	return !now.Before(c.openUntil)
}

// authClearLocked closes the auth latch once the credential file differs from the one that
// failed, or the latch has run an hour; it reloads the credential then, through the same reader
// as the load, so a link is refused here too. It reports whether the latch is closed. Callers
// hold c.mu.
func (c *trackerClient) authClearLocked(now time.Time) bool {
	if !c.authOpen {
		return true
	}
	mod := fileMod(c.cfg.authPath)
	if mod.Equal(c.authMod) && now.Sub(c.authAt) < trAuthLatch {
		return false
	}
	if u, p, why := readTrackerAuth(c.cfg.authPath); why == "" && u != "" {
		c.user, c.pass, c.credMod = u, p, mod
	}
	c.authOpen = false
	return true
}

func (c *trackerClient) record(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	switch {
	case err == nil || errors.Is(err, errTrackerNotFound) || errors.Is(err, errTrackerInvalid):
		c.fails, c.backoff, c.last = 0, 0, ""
	case errors.Is(err, errTrackerAuth):
		// The latch keys on the file the failing credential came from, so a file already
		// rewritten before the failure reloads on the next check.
		c.authOpen, c.authAt, c.authMod, c.last = true, now, c.credMod, "auth"
	default:
		c.fails++
		c.last = "unavailable"
		if c.fails >= trOpenAfter {
			if c.backoff == 0 {
				c.backoff = trBackoffFirst
			} else {
				c.backoff = min(2*c.backoff, trBackoffCap)
			}
			c.openUntil = now.Add(c.backoff)
		}
	}
}

// breaker names the breaker's state: "" closed, "auth" or "unavailable" open.
func (c *trackerClient) breaker() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	switch {
	case !c.authClearLocked(now):
		return "auth"
	case now.Before(c.openUntil):
		return "unavailable"
	}
	return ""
}

// call is one unary call: one frame out, one frame back, the status from the trailers.
func (c *trackerClient) call(ctx context.Context, path string, req []byte, timeout time.Duration) (pbMsg, error) {
	if c == nil {
		return nil, errTrackerUnavailable
	}
	if !c.allow() {
		return nil, errTrackerPaused
	}
	c.mu.Lock()
	user, pass := c.user, c.pass
	c.mu.Unlock()
	m, err := c.do(ctx, path, req, timeout, user, pass, trMapCall)
	c.record(err)
	return m, err
}

// Merge pause lengths (D-132 §4.6).
const (
	trMergeNoMergePause = time.Hour
	trMergeAuthPause    = 5 * time.Minute
	trMergeBackoffFirst = time.Minute
	trMergeBackoffCap   = 30 * time.Minute
)

// mergePaused reports whether RecordMerge may not be called now, and why ("" when it may).
func (c *trackerClient) mergePaused(now time.Time) (bool, string) {
	if c == nil {
		return true, "unavailable"
	}
	c.mergeMu.Lock()
	defer c.mergeMu.Unlock()
	if now.Before(c.mergePauseUntil) {
		return true, c.mergePauseWhy
	}
	return false, ""
}

// devDoneOff reports whether the tracker refused confirmations from GAOS within the last hour.
func (c *trackerClient) devDoneOff(now time.Time) bool {
	if c == nil {
		return true
	}
	c.mergeMu.Lock()
	defer c.mergeMu.Unlock()
	return now.Before(c.devDoneOffUntil)
}

// mergeState is the connection's merge state for the Integrations row: "" when nothing holds it.
func (c *trackerClient) mergeState() string {
	if c == nil {
		return ""
	}
	now := c.now()
	if paused, why := c.mergePaused(now); paused {
		return why
	}
	if c.devDoneOff(now) {
		return "confirmations not granted"
	}
	return ""
}

// recordMerge pauses RecordMerge after an answer, per §4.6's table; a good answer resets the backoff.
func (c *trackerClient) recordMergeAnswer(err error) {
	c.mergeMu.Lock()
	defer c.mergeMu.Unlock()
	now := c.now()
	pause := func(d time.Duration, why string) { c.mergePauseUntil, c.mergePauseWhy = now.Add(d), why }
	switch {
	case err == nil, errors.Is(err, errTrackerNotFound), errors.Is(err, errTrackerInvalid):
		c.mergeBackoff = 0
	case errors.Is(err, errTrackerNoDevDone):
		c.devDoneOffUntil = now.Add(trMergeNoMergePause)
	case errors.Is(err, errTrackerNoMerge):
		pause(trMergeNoMergePause, "nomerge")
	case errors.Is(err, errTrackerPaused):
		pause(trMergeNoMergePause, "asked to stop")
	case errors.Is(err, errTrackerAuth):
		pause(trMergeAuthPause, "credential refused")
	default:
		if c.mergeBackoff == 0 {
			c.mergeBackoff = trMergeBackoffFirst
		} else {
			c.mergeBackoff = min(2*c.mergeBackoff, trMergeBackoffCap)
		}
		pause(c.mergeBackoff, "unavailable")
	}
}

// callMerge is RecordMerge's call (D-132 §4.6): the same transport as call, but it never touches the
// shared breaker or the auth latch, and it keeps its own pause.
func (c *trackerClient) callMerge(ctx context.Context, req []byte, devDone bool, timeout time.Duration) (pbMsg, error) {
	if c == nil {
		return nil, errTrackerUnavailable
	}
	if paused, _ := c.mergePaused(c.now()); paused {
		return nil, errTrackerPaused
	}
	c.mu.Lock()
	user, pass := c.user, c.pass
	c.mu.Unlock()
	mode := trMapMerge
	if devDone {
		mode = trMapDevDone
	}
	m, err := c.do(ctx, trPathRecordMerge, req, timeout, user, pass, mode)
	c.recordMergeAnswer(err)
	return m, err
}

// trOutcome is a call's outcome for its traffic record (D-107 §7.6): failed
// means auth or unavailable, the codes the breaker counts as failures.
func trOutcome(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, errTrackerNotFound):
		return "notfound"
	case errors.Is(err, errTrackerInvalid):
		return "invalid"
	case errors.Is(err, errTrackerAuth):
		return "auth"
	case errors.Is(err, errTrackerNoMerge):
		return "nomerge"
	case errors.Is(err, errTrackerNoDevDone):
		return "nodevdone"
	case errors.Is(err, errTrackerPaused):
		return "paused"
	}
	return "unavailable"
}

// trMap selects how do turns an answer's status into an error: the shared mapping of ListPeople,
// GetTask and AddComment, or RecordMerge's own (D-132 §4.6).
type trMap int

const (
	trMapCall    trMap = iota // today's mapping (§3.2 of the contract design)
	trMapMerge                // RecordMerge, plain
	trMapDevDone              // RecordMerge with mark_dev_done
)

// mapStatus turns an HTTP status and a grpc-status into the call's error; nil for a good answer.
func (mode trMap) mapStatus(httpStatus int, code string) error {
	if mode != trMapCall && (httpStatus == http.StatusNotFound || httpStatus == http.StatusNotImplemented) {
		return errTrackerNoMerge // a tracker (or a proxy) that does not know the path
	}
	if httpStatus != http.StatusOK {
		return errTrackerUnavailable
	}
	switch code {
	case "0":
		return nil
	case "5":
		return errTrackerNotFound
	case "3":
		return errTrackerInvalid
	}
	if mode == trMapCall {
		if code == "7" || code == "8" || code == "16" {
			return errTrackerAuth
		}
		return errTrackerUnavailable
	}
	switch code {
	case "12":
		return errTrackerNoMerge
	case "7":
		if mode == trMapDevDone {
			return errTrackerNoDevDone
		}
		return errTrackerNoMerge
	case "8":
		return errTrackerPaused
	case "16":
		return errTrackerAuth
	}
	return errTrackerUnavailable
}

func (c *trackerClient) do(ctx context.Context, path string, req []byte, timeout time.Duration, user, pass string, mode trMap) (m pbMsg, err error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	frame := make([]byte, 5, 5+len(req))
	binary.BigEndian.PutUint32(frame[1:], uint32(len(req)))
	frame = append(frame, req...)
	// D-107 §7.6: one traffic record on every return path, with the raw gRPC code
	// read (-1 when none) and the outcome mapped from the error do returns.
	var trace *trafficOut
	if rec := trafficRec(); rec.on() {
		trace = &trafficOut{label: trafficTracker, start: time.Now(), method: http.MethodPost, grpc: -1, rb: -1,
			qb: int64(len(frame))}
		if u, perr := url.Parse(c.base + path); perr == nil {
			trace.host, trace.path = u.Host, trafficPath("", u.EscapedPath())
		}
		defer func() {
			trace.dur, trace.outcome = time.Since(trace.start), trOutcome(err)
			rec.out(*trace)
		}()
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(frame))
	if err != nil {
		return nil, errTrackerUnavailable
	}
	r.Header.Set("content-type", "application/grpc")
	r.Header.Set("te", "trailers")
	r.Header.Set("authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(user+":"+pass)))
	resp, err := c.hc.Do(r)
	if err != nil {
		if trace != nil {
			trace.errCls = trafficErrClass(err)
		}
		return nil, errTrackerUnavailable
	}
	defer resp.Body.Close()
	if trace != nil {
		trace.status, trace.rb = resp.StatusCode, resp.ContentLength
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, trMaxAnswer+1))
	if err != nil || len(body) > trMaxAnswer {
		return nil, errTrackerUnavailable
	}
	if resp.StatusCode != http.StatusOK {
		return nil, mode.mapStatus(resp.StatusCode, "")
	}
	code := resp.Trailer.Get("grpc-status")
	if code == "" {
		code = resp.Header.Get("grpc-status") // a trailers-only answer
	}
	if n, cerr := strconv.Atoi(code); cerr == nil && trace != nil && n >= 0 {
		trace.grpc = n
	}
	if err := mode.mapStatus(http.StatusOK, code); err != nil {
		return nil, err
	}
	// Exactly one uncompressed frame, or nothing is decoded.
	if len(body) < 5 || body[0] != 0 || int(binary.BigEndian.Uint32(body[1:5])) != len(body)-5 {
		return nil, errTrackerUnavailable
	}
	m, err = pbParse(body[5:])
	if err != nil {
		return nil, errTrackerUnavailable
	}
	return m, nil
}

// trPerson is a cached tracker person. The contract returns active people only.
type trPerson struct {
	ID, Username, Name, Role, GitHub, WhatsApp string
	WAActive, Checked                          bool
}

var trNumberPattern = regexp.MustCompile(`^[1-9][0-9]{6,14}$`)

// usable reports whether a WhatsApp line may be sent to the person.
func (p trPerson) usable() bool { return p.WAActive && trNumberPattern.MatchString(p.WhatsApp) }

func (p trPerson) jid() string { return p.WhatsApp + "@s.whatsapp.net" }

// listPeople reads one page of active people and the total.
func (c *trackerClient) listPeople(ctx context.Context, page int) ([]trPerson, int, error) {
	var w pbWriter
	w.uvarint(fListPeopleReqPage, uint64(page))
	w.uvarint(fListPeopleReqPageSize, trPageSize)
	m, err := c.call(ctx, trPathListPeople, w.b, trCallTimeout)
	if err != nil {
		return nil, 0, err
	}
	us, err := m.msgs(fListPeopleRespPeople)
	if err != nil {
		return nil, 0, errTrackerUnavailable
	}
	out := make([]trPerson, 0, len(us))
	for _, u := range us {
		out = append(out, trPerson{ID: u.str(fPersonID), Username: u.str(fPersonUsername), Name: u.str(fPersonDisplayName),
			Role: u.str(fPersonRole), GitHub: u.str(fPersonGitHubLogin), Checked: u.boolean(fPersonGitHubVerified),
			WhatsApp: u.str(fPersonWhatsApp), WAActive: u.boolean(fPersonWhatsAppActive)})
	}
	return out, int(m.uint(fListPeopleRespTotal)), nil
}

// trTaskRow is the part of a task GAOS reads.
type trTaskRow struct {
	Code, ProductCode, QAID string
	State                   int
	// D-132: the task's page, its title and its assignees' person ids. A tracker on the older v1
	// answers none of them.
	URL, Title string
	Assignees  []string
}

// trTaskOf decodes a Task message.
func trTaskOf(t pbMsg) trTaskRow {
	return trTaskRow{Code: t.str(fTaskCode), ProductCode: t.str(fTaskProductCode), State: int(t.uint(fTaskState)),
		QAID: t.str(fTaskQAPersonID), URL: t.str(fTaskURL), Title: t.str(fTaskTitle), Assignees: t.strs(fTaskAssignees)}
}

// getTask reads one task. A missing task, or a state outside the enum, is errTrackerUnchecked:
// the call succeeded (the breaker resets), but GAOS cannot tell whether the code is valid.
func (c *trackerClient) getTask(ctx context.Context, code string, timeout time.Duration) (trTaskRow, error) {
	var w pbWriter
	w.str(fGetTaskReqCode, code)
	m, err := c.call(ctx, trPathGetTask, w.b, timeout)
	if err != nil {
		return trTaskRow{}, err
	}
	if _, ok := m.last(fGetTaskRespTask); !ok {
		return trTaskRow{}, errTrackerUnchecked
	}
	t, err := m.msg(fGetTaskRespTask)
	if err != nil {
		return trTaskRow{}, errTrackerUnavailable
	}
	row := trTaskOf(t)
	if row.State < taskStateActive || row.State > taskStateDeleted {
		return row, errTrackerUnchecked
	}
	return row, nil
}

// trMergeAnswer is a RecordMerge answer (D-132 §3.1).
type trMergeAnswer struct {
	Outcome int
	Task    trTaskRow
	Reason  string
	Label   string
	Nonce   string
}

// trMaxNonce bounds the tracker's confirmation nonce (D-132 §5.1).
const trMaxNonce = 128

// recordMerge is one RecordMerge (D-132). An answer with no outcome, or one GAOS does not know, is
// errTrackerUnchecked (D-118 (1)).
func (c *trackerClient) recordMerge(ctx context.Context, code, productCode, prURL, personID string, devDone bool,
	nonce string, timeout time.Duration) (trMergeAnswer, error) {
	var w pbWriter
	w.str(fRecordMergeReqCode, code)
	w.str(fRecordMergeReqProduct, productCode)
	w.str(fRecordMergeReqPRURL, prURL)
	w.str(fRecordMergeReqPerson, personID)
	if devDone {
		w.boolean(fRecordMergeReqDevDone, true)
	}
	if nonce != "" {
		w.str(fRecordMergeReqNonce, nonce)
	}
	m, err := c.callMerge(ctx, w.b, devDone, timeout)
	if err != nil {
		return trMergeAnswer{}, err
	}
	a := trMergeAnswer{Outcome: int(m.uint(fRecordMergeRespOutcome)), Reason: m.str(fRecordMergeRespReason),
		Label: m.str(fRecordMergeRespLabel), Nonce: m.str(fRecordMergeRespNonce)}
	if t, err := m.msg(fRecordMergeRespTask); err == nil {
		a.Task = trTaskOf(t)
	}
	if a.Outcome < mergeOutcomeRecorded || a.Outcome > mergeOutcomeRefused {
		return a, errTrackerUnchecked
	}
	return a, nil
}

func (c *trackerClient) addComment(ctx context.Context, code, text string) error {
	var w pbWriter
	w.str(fAddCommentReqCode, code)
	w.str(fAddCommentReqText, text)
	_, err := c.call(ctx, trPathAddComment, w.b, trCallTimeout)
	return err
}

// ---------------------------------------------------------------- the people directory

type trCounts struct{ People, Linked, Usable, Conflicts int }

type trackerPeople struct {
	cl      *trackerClient
	enabled func(ctx context.Context) bool
	now     func() time.Time
	logf    func(string, ...any)
	name    string
	kick    chan struct{}

	mu      sync.RWMutex
	byID    map[string]trPerson
	byLogin map[string]trPerson
	counts  trCounts
	capped  bool
	lastOK  time.Time
	lastErr string
	loaded  bool
}

func newTrackerPeople(cl *trackerClient, enabled func(context.Context) bool) *trackerPeople {
	return &trackerPeople{cl: cl, enabled: enabled, now: time.Now, logf: func(string, ...any) {}, kick: make(chan struct{}, 1)}
}

// refresh reads every page. A failure keeps the directory it had.
func (d *trackerPeople) refresh(ctx context.Context) error {
	var all []trPerson
	total, capped := 0, false
	for page := 1; ; page++ {
		if page > trMaxPages {
			capped = len(all) < total
			break
		}
		ps, t, err := d.cl.listPeople(ctx, page)
		if err != nil {
			d.mu.Lock()
			d.lastErr = trErrorClass(err)
			d.mu.Unlock()
			return err
		}
		total = t
		all = append(all, ps...)
		if len(ps) == 0 || len(all) >= total {
			break
		}
	}
	byID, byLogin := map[string]trPerson{}, map[string]trPerson{}
	holders := map[string]int{}
	var n trCounts
	for _, p := range all {
		if p.ID == "" {
			continue
		}
		byID[p.ID] = p
		n.People++
		if p.usable() {
			n.Usable++
		}
		if l := strings.ToLower(strings.TrimSpace(p.GitHub)); p.Checked && l != "" {
			n.Linked++
			holders[l]++
			byLogin[l] = p
		}
	}
	for l, k := range holders {
		if k > 1 {
			delete(byLogin, l) // a login two people hold routes to nobody
			n.Conflicts++
		}
	}
	d.mu.Lock()
	d.byID, d.byLogin, d.counts, d.capped, d.lastOK, d.lastErr, d.loaded = byID, byLogin, n, capped, d.now(), "", true
	d.mu.Unlock()
	return nil
}

// clear forgets every person: no binding names this profile.
func (d *trackerPeople) clear() {
	d.mu.Lock()
	d.byID, d.byLogin, d.counts, d.capped, d.lastOK, d.lastErr, d.loaded = nil, nil, trCounts{}, false, time.Time{}, "", false
	d.mu.Unlock()
}

// Kick asks Run for a pass now (a binding changed).
func (d *trackerPeople) Kick() {
	if d == nil {
		return
	}
	select {
	case d.kick <- struct{}{}:
	default:
	}
}

// Run refreshes every 15 minutes while a binding names this profile.
func (d *trackerPeople) Run(ctx context.Context) {
	t := time.NewTicker(trRefreshEvery)
	defer t.Stop()
	for {
		if d.enabled(ctx) {
			if err := d.refresh(ctx); err != nil {
				d.logf("tracker: %s: the people directory could not be refreshed: %s", d.name, trErrorClass(err))
			}
		} else {
			d.clear()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-d.kick:
		}
	}
}

func (d *trackerPeople) person(id string) (trPerson, bool) {
	if d == nil {
		return trPerson{}, false
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	p, ok := d.byID[id]
	return p, ok
}

func (d *trackerPeople) login(l string) (trPerson, bool) {
	if d == nil {
		return trPerson{}, false
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	p, ok := d.byLogin[strings.ToLower(strings.TrimSpace(l))]
	return p, ok
}

// trSnapshot is a directory as the Integrations view reads it.
type trSnapshot struct {
	Counts  trCounts
	Capped  bool
	LastOK  time.Time
	LastErr string
	Loaded  bool
	People  []trPerson
}

func (d *trackerPeople) snapshot() trSnapshot {
	if d == nil {
		return trSnapshot{}
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	s := trSnapshot{Counts: d.counts, Capped: d.capped, LastOK: d.lastOK, LastErr: d.lastErr, Loaded: d.loaded}
	for _, p := range d.byID {
		s.People = append(s.People, p)
	}
	sort.Slice(s.People, func(i, j int) bool { return s.People[i].Username < s.People[j].Username })
	return s
}

// ---------------------------------------------------------------- the validation cache

type taskCheck struct {
	Result string // "ok" | "unknown" | "unchecked"
	QAID   string
	At     time.Time
	// D-132: what the merge write-back needs from the same GetTask.
	URL, Title string
	Assignees  []string
}

// fresh is how long a result stands: an unchecked one is asked again sooner.
func (v taskCheck) fresh() time.Duration {
	if v.Result == "unchecked" {
		return trUncheckedFresh
	}
	return trCheckFresh
}

type taskChecks struct {
	mu  sync.Mutex
	max int
	ll  *list.List
	m   map[string]*list.Element
}

type taskCheckEntry struct {
	key string
	v   taskCheck
}

func newTaskChecks(max int) *taskChecks {
	return &taskChecks{max: max, ll: list.New(), m: map[string]*list.Element{}}
}

func taskCheckKey(conn, productCode, code string) string {
	return conn + "|" + strings.ToLower(productCode) + "|" + code
}

func (c *taskChecks) get(key string, now time.Time) (taskCheck, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	if !ok {
		return taskCheck{}, false
	}
	v := e.Value.(*taskCheckEntry).v
	if now.Sub(v.At) >= v.fresh() {
		c.ll.Remove(e)
		delete(c.m, key)
		return taskCheck{}, false
	}
	c.ll.MoveToFront(e)
	return v, true
}

func (c *taskChecks) put(key string, v taskCheck) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[key]; ok {
		e.Value.(*taskCheckEntry).v = v
		c.ll.MoveToFront(e)
		return
	}
	c.m[key] = c.ll.PushFront(&taskCheckEntry{key: key, v: v})
	for c.ll.Len() > c.max {
		old := c.ll.Back()
		c.ll.Remove(old)
		delete(c.m, old.Value.(*taskCheckEntry).key)
	}
}

func (c *taskChecks) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	c.m = map[string]*list.Element{}
}

func (c *taskChecks) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}

// ---------------------------------------------------------------- the link (§6.3)

// trackerConn is one installed profile: its settings, client, people and recent lookups.
type trackerConn struct {
	name   string
	cfg    trackerConfig
	cl     *trackerClient // nil unless the state is "on"
	people *trackerPeople

	mu     sync.Mutex
	recent []bool // the last lookups, true when unchecked
}

// allows reports whether the profile's products file lets productID bind code.
func (c *trackerConn) allows(productID, code string) bool {
	if c == nil {
		return false
	}
	want, ok := c.cfg.products[productID]
	return ok && (want == "*" || strings.EqualFold(want, code))
}

func (c *trackerConn) note(unchecked bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.recent = append(c.recent, unchecked)
	if len(c.recent) > trRecentLookups {
		c.recent = c.recent[len(c.recent)-trRecentLookups:]
	}
}

// uncheckedRecent is how many of the last lookups were unchecked, and whether all of a full window were.
func (c *trackerConn) uncheckedRecent() (n int, all bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, u := range c.recent {
		if u {
			n++
		}
	}
	return n, len(c.recent) == trRecentLookups && n == trRecentLookups
}

// trackerLink is everything the uses share: the profiles and the validation cache.
type trackerLink struct {
	st     Store
	conns  map[string]*trackerConn
	names  []string // sorted
	checks *taskChecks
	now    func() time.Time
}

func newTrackerLink(st Store, profiles []trackerConfig) *trackerLink {
	l := &trackerLink{st: st, conns: map[string]*trackerConn{}, checks: newTaskChecks(trCheckEntries), now: time.Now}
	for _, cfg := range profiles {
		c := &trackerConn{name: cfg.name, cfg: cfg, cl: newTrackerClient(cfg)}
		name := cfg.name
		c.people = newTrackerPeople(c.cl, func(ctx context.Context) bool { return l.named(ctx, name) })
		c.people.name = name
		l.conns[name] = c
		l.names = append(l.names, name)
	}
	sort.Strings(l.names)
	return l
}

// sortedNames is the installed profiles' names, sorted; none for a nil link.
func (l *trackerLink) sortedNames() []string {
	if l == nil {
		return nil
	}
	return l.names
}

// conn is an installed profile by name.
func (l *trackerLink) conn(name string) (*trackerConn, bool) {
	if l == nil {
		return nil, false
	}
	c, ok := l.conns[name]
	return c, ok
}

// installed reports whether a profile of that name was loaded, whatever its state.
func (l *trackerLink) installed(name string) bool {
	_, ok := l.conn(name)
	return ok
}

// binding is the product's enabled task-tracker binding.
func (l *trackerLink) binding(m Master) (ThirdPartyLink, bool) {
	b, ok := thirdPartyOf(m, ThirdPartyTaskTracker)
	return b, ok && b.Enabled && b.Connection != ""
}

// named reports whether some product has an enabled binding naming the profile.
func (l *trackerLink) named(ctx context.Context, name string) bool {
	if l == nil || l.st == nil {
		return false
	}
	ps, err := l.st.Products(ctx)
	if err != nil {
		return false
	}
	for _, p := range ps {
		if m, err := l.st.Master(ctx, p.ID); err == nil {
			if b, ok := l.binding(m); ok && b.Connection == name {
				return true
			}
		}
	}
	return false
}

// kick wakes every profile's people directory.
func (l *trackerLink) kick() {
	if l == nil {
		return
	}
	for _, c := range l.conns {
		c.people.Kick()
	}
}

// ready is trackerReady (§6.3): an enabled binding, its profile installed with a client and
// allowing the product and code, a closed breaker, and the product in GAOS_PR_TEMPLATE_PRODUCTS.
func (l *trackerLink) ready(m Master) (ThirdPartyLink, *trackerConn, bool) {
	b, ok := l.binding(m)
	if !ok {
		return ThirdPartyLink{}, nil, false
	}
	c, ok := l.conn(b.Connection)
	if !ok || c.cl == nil || !c.allows(m.ID, b.ProductCode) || c.cl.breaker() != "" || !templateProducts()[m.ID] {
		return ThirdPartyLink{}, nil, false
	}
	return b, c, true
}

// connFor is the product's bound profile when the product is ready; nil otherwise.
func (l *trackerLink) connFor(m Master) *trackerConn {
	if _, c, ok := l.ready(m); ok {
		return c
	}
	return nil
}

// check looks a code up: from the cache unless fresh, else one GetTask. An error leaves the code
// unchecked; it is never assumed valid.
func (l *trackerLink) check(ctx context.Context, c *trackerConn, b ThirdPartyLink, code string, fresh bool) (taskCheck, error) {
	key := taskCheckKey(c.name, b.ProductCode, code)
	now := l.now()
	if !fresh {
		if v, ok := l.checks.get(key, now); ok {
			return v, nil
		}
	}
	timeout := trPollTimeout
	if fresh {
		timeout = trCallTimeout
	}
	t, err := c.cl.getTask(ctx, code, timeout)
	var v taskCheck
	switch {
	case errors.Is(err, errTrackerNotFound):
		v = taskCheck{Result: "unknown", At: now}
	case errors.Is(err, errTrackerUnchecked):
		v = taskCheck{Result: "unchecked", At: now}
	case err != nil:
		return taskCheck{}, err
	case t.State == taskStateArchived || t.State == taskStateDeleted || t.ProductCode != b.ProductCode:
		v = taskCheck{Result: "unknown", At: now}
	default:
		v = taskCheck{Result: "ok", QAID: t.QAID, At: now, URL: t.URL, Title: t.Title, Assignees: t.Assignees}
	}
	c.note(v.Result == "unchecked")
	l.checks.put(key, v)
	return v, nil
}

// bundleTaskCode is the task code a bundle key carries (§6.4): everything after the first ":" of
// a key that is not a pr: key. Task codes never contain ":".
func bundleTaskCode(bundleKey string) string {
	if strings.HasPrefix(bundleKey, "pr:") {
		return ""
	}
	_, code, ok := strings.Cut(bundleKey, ":")
	if !ok {
		return ""
	}
	return code
}
