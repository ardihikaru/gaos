package main

// The GitLab forge: reads, advisory reviews and project pinning (D-114,
// docs/designs/gitlab-forge.md §4.3 and §4.4). One self-hosted GitLab host per
// instance (GAOS_GITLAB_HOST), one review token (GAOS_GITLAB_TOKEN_FILE). The
// write token and the writes are PR 4 of the design.
//
// The client fills the GitHub data types (ghPR, ghFile, ...) so no flow learns
// which forge it talks to. Every GitLab login carries the prefix "gitlab:", so a
// GitLab user never matches a GitHub login. Every body GAOS sends goes through
// glSafeBody: GitLab runs quick actions written in text.

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	glTokenPrefix  = "glpat-"
	glLoginPrefix  = "gitlab:"
	glMinMajor     = 15
	glMinMinor     = 7
	glMaxNotePages = 10  // 1,000 notes: past that the read is refused as transient
	glMaxFiles     = 300 // the changed-file cap of one merge request
	glMaxBody      = ghMaxBody
)

// forgeRefusal is a deterministic GitLab refusal: never retried, named in logs.
type forgeRefusal struct{ Reason string }

func (e *forgeRefusal) Error() string { return "refused: " + e.Reason }

var (
	errFork            = &forgeRefusal{Reason: "fork"}
	errProjectMismatch = &forgeRefusal{Reason: "project-id-mismatch"}
	errProjectChanged  = &forgeRefusal{Reason: "project-id-changed"}
	errTokenCannotRead = &forgeRefusal{Reason: "token-cannot-read"}
	errTooManyFiles    = &forgeRefusal{Reason: "too-many-files"}
)

// glConfig is the GitLab client's configuration.
type glConfig struct {
	host  string
	token string
	ca    *x509.CertPool
	why   string // non-empty: the client is unusable
}

var glHostRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// glHostFromEnv reads GAOS_GITLAB_HOST: a bare host name, no scheme, no port,
// no path. "" (with no reason) when it is not set.
func glHostFromEnv() (host, why string) {
	raw := strings.TrimSpace(os.Getenv("GAOS_GITLAB_HOST"))
	if raw == "" {
		return "", ""
	}
	h := strings.ToLower(raw)
	if !glHostRe.MatchString(h) || len(h) > 100 {
		return "", "GAOS_GITLAB_HOST must be a bare host name (no scheme, no port, no path)"
	}
	return h, ""
}

// glConfigFromEnv reads the host, the review token file and the optional CA bundle.
func glConfigFromEnv() glConfig {
	host, why := glHostFromEnv()
	if why != "" {
		return glConfig{why: why}
	}
	if host == "" {
		return glConfig{why: "GAOS_GITLAB_HOST is not set"}
	}
	c := glConfig{host: host}
	tok, why := glTokenFromVar("GAOS_GITLAB_TOKEN_FILE")
	if why != "" {
		c.why = why
		return c
	}
	if other, _ := glTokenFromVar("GAOS_GITLAB_WRITE_TOKEN_FILE"); other != "" && other == tok {
		c.why = "the GitLab review and write tokens are the same token; each must be its own"
		return c
	}
	c.token = tok
	ca, why := glCAFromEnv()
	if why != "" {
		c.why = why
		c.token = ""
		return c
	}
	c.ca = ca
	return c
}

// glWriteConfigFromEnv reads the host, the write token file (D-115) and the CA
// bundle. The write token must be a token of its own, not the review token.
func glWriteConfigFromEnv() glConfig {
	host, why := glHostFromEnv()
	if why != "" {
		return glConfig{why: why}
	}
	if host == "" {
		return glConfig{why: "GAOS_GITLAB_HOST is not set"}
	}
	c := glConfig{host: host}
	tok, why := glTokenFromVar("GAOS_GITLAB_WRITE_TOKEN_FILE")
	if why != "" {
		c.why = why
		return c
	}
	if other, _ := glTokenFromVar("GAOS_GITLAB_TOKEN_FILE"); other != "" && other == tok {
		c.why = "the GitLab review and write tokens are the same token; each must be its own"
		return c
	}
	c.token = tok
	ca, why := glCAFromEnv()
	if why != "" {
		c.why = why
		c.token = ""
		return c
	}
	c.ca = ca
	return c
}

// glCAFromEnv reads GAOS_GITLAB_CA_FILE: nil for none or an empty file (the
// deploy's placeholder, meaning the system roots), else a pool or a reason.
func glCAFromEnv() (*x509.CertPool, string) {
	p := strings.TrimSpace(os.Getenv("GAOS_GITLAB_CA_FILE"))
	if p == "" {
		return nil, ""
	}
	pem, err := os.ReadFile(p)
	if err == nil && len(bytes.TrimSpace(pem)) == 0 {
		return nil, ""
	}
	pool := x509.NewCertPool()
	if err != nil || !pool.AppendCertsFromPEM(pem) {
		return nil, "the GitLab CA file cannot be read as PEM certificates"
	}
	return pool, ""
}

// glTokenFromVar is the GitLab loader: ghConfigFromVar's rules, the glpat-
// prefix only. It answers the token or a reason, never both.
func glTokenFromVar(name string) (string, string) {
	path := strings.TrimSpace(os.Getenv(name))
	if path == "" {
		return "", name + " is not set"
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return "", "the GitLab token file cannot be read"
	}
	if st.Mode().Perm()&0o077 != 0 {
		return "", "the GitLab token file is readable by group or others; it must be mode 0600"
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", "the GitLab token file cannot be read"
	}
	tok := strings.TrimSpace(string(b))
	switch {
	case tok == "":
		return "", "the GitLab token file holds no token"
	case len(tok) < 20:
		return "", "the GitLab token file holds no token of at least 20 characters"
	case strings.HasPrefix(tok, btConsumerTokenPrefix), strings.HasPrefix(tok, "bt_live_"):
		return "", "the token is a Brain Town credential; a GitLab client must hold its own"
	case strings.HasPrefix(tok, apiTokenPrefix):
		return "", "the token is a GAOS credential; a GitLab client must hold its own"
	case strings.HasPrefix(tok, ghTokenPrefix), strings.HasPrefix(tok, ghTokenFineGrained):
		return "", "the token is a GitHub token, not a GitLab one"
	case strings.HasPrefix(tok, "gldt-"), strings.HasPrefix(tok, "glptt-"), strings.HasPrefix(tok, "glrt-"),
		strings.HasPrefix(tok, "glcbt-"):
		return "", "the token is a GitLab deploy, trigger, runner or job token; a project access token (glpat-) is needed"
	case !strings.HasPrefix(tok, glTokenPrefix):
		return "", "the token is not a GitLab personal or project access token (glpat-)"
	}
	return tok, ""
}

// glPinStore is what the client needs of the store to pin project ids.
type glPinStore interface {
	Masters(ctx context.Context) ([]Master, error)
	PinGitLabProject(ctx context.Context, productID, entry string, id int64) (Result, error)
}

// glClient is the GitLab review client.
type glClient struct {
	host  string
	base  string // https://<host>/api/v4
	token string
	hc    *http.Client
	logf  func(string, ...any)
	st    glPinStore

	role string // "review" or "write": the token the client holds, for the log

	mu   sync.Mutex
	ids  map[string]int64 // lower-cased entry → pinned project id (this process)
	self string

	ciMu    sync.Mutex
	ciCache map[string]glCISetEntry // lower-cased entry → the CI file set last resolved (D-115)
}

// newGLClient builds the client; nil when the configuration is unusable. It
// makes no call: startCheck does the version gate.
func newGLClient(cfg glConfig, st glPinStore) *glClient {
	return newGLClientAs(cfg, st, "gitlab", "review")
}

// newGLClientAs builds a client that records its calls under a traffic platform
// ("gitlab" or "gitlab-write") and names its token's role in the log.
func newGLClientAs(cfg glConfig, st glPinStore, platform, role string) *glClient {
	if cfg.token == "" || cfg.host == "" {
		return nil
	}
	base := "https://" + cfg.host + "/api/v4"
	tr := &http.Transport{DisableCompression: true}
	if cfg.ca != nil {
		tr.TLSClientConfig = &tls.Config{RootCAs: cfg.ca, MinVersion: tls.VersionTLS12}
	}
	return &glClient{host: cfg.host, base: base, token: cfg.token, logf: log.Printf, st: st, role: role,
		ids: map[string]int64{}, ciCache: map[string]glCISetEntry{},
		hc: &http.Client{Timeout: 20 * time.Second,
			Transport:     trafficWrap(platform, base, tr),
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// startCheck is the version gate (15.7 or later, for the merge-request diffs)
// and logs the token's expiry. An error leaves GitLab off for this process.
func (c *glClient) startCheck(ctx context.Context) error {
	var v struct {
		Version string `json:"version"`
	}
	if err := c.get(ctx, "/version", nil, &v); err != nil {
		return fmt.Errorf("the GitLab version could not be read (%s)", ghErrorClass(err))
	}
	if !glVersionOK(v.Version) {
		return errors.New("GitLab older than 15.7")
	}
	var t struct {
		ExpiresAt string `json:"expires_at"`
	}
	if err := c.get(ctx, "/personal_access_tokens/self", nil, &t); err == nil {
		exp := t.ExpiresAt
		if exp == "" {
			exp = "never"
		}
		c.logf("gitlab: %s token expires %s", c.role, exp)
	}
	return nil
}

// glVersionOK reports a version of 15.7 or later ("16.11.2-ee" → true).
func glVersionOK(v string) bool {
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(strings.TrimLeft(parts[1], " "))
	if err1 != nil || err2 != nil {
		return false
	}
	return major > glMinMajor || (major == glMinMajor && minor >= glMinMinor)
}

// do sends one request. A 429 is retried at most twice; nothing else is.
// A non-2xx answer is a *ghError: the status, never the body.
func (c *glClient) do(ctx context.Context, method, path string, q url.Values, body any) ([]byte, http.Header, error) {
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, nil, err
		}
		payload = b
	}
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		var rd io.Reader
		if payload != nil {
			rd = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rd)
		if err != nil {
			return nil, nil, err
		}
		req.Header.Set("PRIVATE-TOKEN", c.token)
		req.Header.Set("Accept", "application/json")
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := c.hc.Do(req)
		if err != nil {
			return nil, nil, err
		}
		out, rerr := io.ReadAll(io.LimitReader(resp.Body, glMaxBody))
		resp.Body.Close()
		if rerr != nil {
			return nil, nil, rerr
		}
		if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
			return out, resp.Header, nil
		}
		ge := &ghError{Status: resp.StatusCode, Limited: resp.StatusCode == http.StatusTooManyRequests}
		if resp.StatusCode != http.StatusTooManyRequests || attempt == 2 {
			return nil, nil, ge
		}
		wait := 2 * time.Second
		if n, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && n >= 0 {
			wait = time.Duration(n) * time.Second
		}
		if wait > 10*time.Second {
			wait = 10 * time.Second
		}
		last = ge
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(wait):
		}
	}
	return nil, nil, last
}

func (c *glClient) get(ctx context.Context, path string, q url.Values, out any) error {
	b, _, err := c.do(ctx, http.MethodGet, path, q, nil)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

// glRefOK is git's ref-name rule, in the part GAOS needs before a branch goes into a URL.
func glRefOK(b string) bool {
	if b == "" || len(b) > 255 || strings.HasPrefix(b, "/") || strings.HasSuffix(b, "/") || strings.HasSuffix(b, ".lock") ||
		strings.HasSuffix(b, ".") || strings.Contains(b, "..") || strings.Contains(b, "//") || strings.Contains(b, "@{") {
		return false
	}
	for _, r := range b {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(" ~^:?*[\\#%", r) {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------- project pinning

// projectID is the entry's pinned project id. The first call resolves the path
// and pins it on every product that lists the entry; a later id that differs is
// refused (D-114, project pinning). A transient error pins nothing.
func (c *glClient) projectID(ctx context.Context, owner, repo string) (int64, error) {
	entry := strings.ToLower(owner + "/" + repo)
	ref, ok := parseRepo(entry)
	if !ok || ref.Forge != forgeGitLab {
		return 0, &forgeRefusal{Reason: "repo-refused"}
	}
	c.mu.Lock()
	id, cached := c.ids[entry]
	c.mu.Unlock()
	if cached {
		return id, nil
	}
	var p struct {
		ID int64 `json:"id"`
	}
	if err := c.get(ctx, "/projects/"+url.PathEscape(ref.Path), nil, &p); err != nil {
		var ge *ghError
		if errors.As(err, &ge) && (ge.Status == 404 || ge.Status == 403) {
			return 0, errTokenCannotRead
		}
		return 0, err
	}
	if p.ID <= 0 {
		return 0, &ghError{Status: 502}
	}
	if c.st != nil {
		ms, err := c.st.Masters(ctx)
		if err != nil {
			return 0, err
		}
		for _, m := range ms {
			if !glListsEntry(m, entry) {
				continue
			}
			if pinned := m.GitLabProjects[entry]; pinned != 0 {
				if pinned != p.ID {
					c.logf("gitlab: %s now names another project; refused until its pin is cleared", entry)
					return 0, errProjectChanged
				}
				continue
			}
			if _, err := c.st.PinGitLabProject(ctx, m.ID, entry, p.ID); err != nil && !errors.Is(err, ErrNotFound) {
				return 0, err
			}
		}
	}
	c.mu.Lock()
	c.ids[entry] = p.ID
	c.mu.Unlock()
	return p.ID, nil
}

// glListsEntry reports whether a product lists the entry anywhere GAOS reads one.
func glListsEntry(m Master, entry string) bool {
	for _, set := range [][]string{m.Repos, m.AutoFix.TargetRepos, m.AutoFix.AutomationRepos} {
		for _, r := range set {
			if strings.EqualFold(strings.TrimSpace(r), entry) {
				return true
			}
		}
	}
	return false
}

// checkProject is the frame check: the frame's project id must equal the pinned one.
func (c *glClient) checkProject(ctx context.Context, owner, repo string, frameID int64) error {
	id, err := c.projectID(ctx, owner, repo)
	if err != nil {
		return err
	}
	if frameID != id {
		return errProjectMismatch
	}
	return nil
}

func (c *glClient) projectPath(ctx context.Context, owner, repo string) (string, error) {
	id, err := c.projectID(ctx, owner, repo)
	if err != nil {
		return "", err
	}
	return "/projects/" + strconv.FormatInt(id, 10), nil
}

// MemStore.PinGitLabProject writes a pin only when none is there.
func (s *MemStore) PinGitLabProject(ctx context.Context, productID, entry string, id int64) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.masterPtr(productID)
	if m == nil {
		return Result{}, ErrNotFound
	}
	key := strings.ToLower(strings.TrimSpace(entry))
	if pinned := m.GitLabProjects[key]; pinned != 0 {
		if pinned != id {
			return Result{}, errProjectChanged
		}
		return Result{}, nil
	}
	if m.GitLabProjects == nil {
		m.GitLabProjects = map[string]int64{}
	}
	m.GitLabProjects[key] = id
	c := m.Clone()
	return Result{Master: &c}, nil
}

// ---------------------------------------------------------------- merge requests

type glMR struct {
	IID             int        `json:"iid"`
	ProjectID       int64      `json:"project_id"`
	SourceProjectID int64      `json:"source_project_id"`
	TargetProjectID int64      `json:"target_project_id"`
	Title           string     `json:"title"`
	Description     string     `json:"description"`
	State           string     `json:"state"`
	Draft           bool       `json:"draft"`
	WIP             bool       `json:"work_in_progress"`
	WebURL          string     `json:"web_url"`
	Labels          []string   `json:"labels"`
	ChangesCount    string     `json:"changes_count"`
	MergeCommitSHA  string     `json:"merge_commit_sha"`
	SquashCommitSHA string     `json:"squash_commit_sha"`
	MergedAt        *time.Time `json:"merged_at"`
	SourceBranch    string     `json:"source_branch"`
	TargetBranch    string     `json:"target_branch"`
	SHA             string     `json:"sha"`
	Author          struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	} `json:"author"`
}

func (c *glClient) mergeRequest(ctx context.Context, owner, repo string, n int) (glMR, string, error) {
	pp, err := c.projectPath(ctx, owner, repo)
	if err != nil {
		return glMR{}, "", err
	}
	var mr glMR
	if err := c.get(ctx, pp+"/merge_requests/"+strconv.Itoa(n), nil, &mr); err != nil {
		return glMR{}, pp, err
	}
	id, _ := c.projectID(ctx, owner, repo)
	if mr.ProjectID != 0 && mr.ProjectID != id {
		return glMR{}, pp, errProjectMismatch
	}
	return mr, pp, nil
}

// pullRequest is the merge request as a ghPR. A fork is refused whatever
// GAOS_PR_ALLOW_FORKS says.
func (c *glClient) pullRequest(ctx context.Context, owner, repo string, n int) (ghPR, error) {
	mr, pp, err := c.mergeRequest(ctx, owner, repo, n)
	if err != nil {
		return ghPR{}, err
	}
	entry := owner + "/" + repo
	var pr ghPR
	pr.Number, pr.Title, pr.Body, pr.HTMLURL = mr.IID, mr.Title, mr.Description, mr.WebURL
	pr.Draft = mr.Draft || mr.WIP
	switch mr.State {
	case "merged":
		pr.State, pr.Merged = "closed", true
	case "closed", "locked":
		pr.State = "closed"
	default:
		pr.State = "open"
	}
	if mr.Author.Username != "" {
		pr.User.Login = glLoginPrefix + mr.Author.Username
	}
	for _, l := range mr.Labels {
		pr.Labels = append(pr.Labels, struct {
			Name string `json:"name"`
		}{Name: l})
	}
	if cnt, err := strconv.Atoi(mr.ChangesCount); err == nil {
		pr.ChangedFiles = cnt
	} else if strings.HasSuffix(mr.ChangesCount, "+") {
		pr.ChangedFiles = glMaxFiles + 1
	}
	pr.MergeCommitSHA = mr.MergeCommitSHA
	if pr.MergeCommitSHA == "" {
		pr.MergeCommitSHA = mr.SquashCommitSHA
	}
	pr.MergedAt = mr.MergedAt
	pr.Head.Ref, pr.Head.SHA, pr.Base.Ref = mr.SourceBranch, mr.SHA, mr.TargetBranch
	pr.Base.Repo.FullName = entry
	if mr.SourceProjectID != 0 && mr.TargetProjectID != 0 && mr.SourceProjectID != mr.TargetProjectID {
		pr.Head.Repo.FullName = "fork:" + strconv.FormatInt(mr.SourceProjectID, 10)
		return pr, errFork
	}
	pr.Head.Repo.FullName = entry
	assoc, err := c.association(ctx, pp, mr.Author.ID)
	if err != nil {
		return ghPR{}, err
	}
	pr.AuthorAssociation = assoc
	return pr, nil
}

// association maps a member's access level: 40+ OWNER, 30-39 MEMBER, anything
// else (a lower level, an inactive member, a 404) NONE. Never "".
func (c *glClient) association(ctx context.Context, pp string, userID int64) (string, error) {
	if userID <= 0 {
		return "NONE", nil
	}
	var m struct {
		AccessLevel int    `json:"access_level"`
		State       string `json:"state"`
	}
	if err := c.get(ctx, pp+"/members/all/"+strconv.FormatInt(userID, 10), nil, &m); err != nil {
		var ge *ghError
		if errors.As(err, &ge) && ge.Status == 404 {
			return "NONE", nil
		}
		return "", err
	}
	return glAssociation(m.AccessLevel, m.State), nil
}

func glAssociation(level int, state string) string {
	switch {
	case state != "" && state != "active":
		return "NONE"
	case level >= 40:
		return "OWNER"
	case level >= 30:
		return "MEMBER"
	}
	return "NONE"
}

func (c *glClient) pullState(ctx context.Context, owner, repo string, n int) (ghPRState, error) {
	pr, err := c.pullRequest(ctx, owner, repo, n)
	if err != nil && !errors.Is(err, errFork) {
		return ghPRState{}, err
	}
	return ghPRState{Draft: pr.Draft, Merged: pr.Merged, State: pr.State, Title: pr.Title,
		Author: pr.User.Login, Head: pr.Head.Ref, Base: pr.Base.Ref, Body: pr.Body, HeadSHA: pr.Head.SHA,
		ChangedFiles: pr.ChangedFiles}, nil
}

// pullFiles is the merge request's diffs: more than 300 files is errTooManyFiles.
func (c *glClient) pullFiles(ctx context.Context, owner, repo string, n int) ([]ghFile, error) {
	pp, err := c.projectPath(ctx, owner, repo)
	if err != nil {
		return nil, err
	}
	var all []ghFile
	for page := 1; ; page++ {
		var diffs []struct {
			OldPath     string `json:"old_path"`
			NewPath     string `json:"new_path"`
			Diff        string `json:"diff"`
			NewFile     bool   `json:"new_file"`
			RenamedFile bool   `json:"renamed_file"`
			DeletedFile bool   `json:"deleted_file"`
		}
		q := url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}}
		if err := c.get(ctx, pp+"/merge_requests/"+strconv.Itoa(n)+"/diffs", q, &diffs); err != nil {
			return nil, err
		}
		for _, d := range diffs {
			f := ghFile{Filename: d.NewPath, Patch: d.Diff, Status: "modified"}
			switch {
			case d.NewFile:
				f.Status = "added"
			case d.DeletedFile:
				f.Status = "removed"
			case d.RenamedFile:
				f.Status, f.PreviousFilename = "renamed", d.OldPath
			}
			f.Additions, f.Deletions = glCountLines(d.Diff)
			all = append(all, f)
		}
		if len(all) > glMaxFiles {
			return nil, errTooManyFiles
		}
		if len(diffs) < 100 {
			break
		}
	}
	return all, nil
}

func glCountLines(diff string) (add, del int) {
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
		case strings.HasPrefix(l, "+"):
			add++
		case strings.HasPrefix(l, "-"):
			del++
		}
	}
	return add, del
}

// pullCommitAuthors is the merge request's author: GitLab commits carry no username.
func (c *glClient) pullCommitAuthors(ctx context.Context, owner, repo string, n int) ([]string, error) {
	mr, _, err := c.mergeRequest(ctx, owner, repo, n)
	if err != nil {
		return nil, err
	}
	if mr.Author.Username == "" {
		return nil, nil
	}
	return []string{glLoginPrefix + mr.Author.Username}, nil
}

// commitAuthor is the author of the merge request the commit belongs to.
func (c *glClient) commitAuthor(ctx context.Context, owner, repo, sha string) (string, error) {
	pp, err := c.projectPath(ctx, owner, repo)
	if err != nil {
		return "", err
	}
	var mrs []glMR
	if err := c.get(ctx, pp+"/repository/commits/"+url.PathEscape(sha)+"/merge_requests", nil, &mrs); err != nil {
		return "", err
	}
	if len(mrs) == 0 || mrs[0].Author.Username == "" {
		return "", nil
	}
	return glLoginPrefix + mrs[0].Author.Username, nil
}

// selfLogin is the review token's own login, prefixed.
func (c *glClient) selfLogin(ctx context.Context) (string, error) {
	c.mu.Lock()
	if c.self != "" {
		s := c.self
		c.mu.Unlock()
		return s, nil
	}
	c.mu.Unlock()
	var u struct {
		Username string `json:"username"`
	}
	if err := c.get(ctx, "/user", nil, &u); err != nil {
		return "", err
	}
	if u.Username == "" {
		return "", errors.New("the GitLab token names no user")
	}
	c.mu.Lock()
	c.self = glLoginPrefix + u.Username
	s := c.self
	c.mu.Unlock()
	return s, nil
}

func (c *glClient) project(ctx context.Context, owner, repo string) (struct {
	DefaultBranch string `json:"default_branch"`
	Visibility    string `json:"visibility"`
}, error) {
	var p struct {
		DefaultBranch string `json:"default_branch"`
		Visibility    string `json:"visibility"`
	}
	pp, err := c.projectPath(ctx, owner, repo)
	if err != nil {
		return p, err
	}
	err = c.get(ctx, pp, nil, &p)
	return p, err
}

func (c *glClient) repoDefault(ctx context.Context, owner, repo string) (string, error) {
	p, err := c.project(ctx, owner, repo)
	return p.DefaultBranch, err
}

type glBranch struct {
	Protected bool `json:"protected"`
	Commit    struct {
		ID string `json:"id"`
	} `json:"commit"`
}

func (c *glClient) branch(ctx context.Context, owner, repo, name string) (glBranch, error) {
	var b glBranch
	if !glRefOK(name) {
		return b, &forgeRefusal{Reason: "branch-name"}
	}
	pp, err := c.projectPath(ctx, owner, repo)
	if err != nil {
		return b, err
	}
	err = c.get(ctx, pp+"/repository/branches/"+url.PathEscape(name), nil, &b)
	return b, err
}

func (c *glClient) branchProtected(ctx context.Context, owner, repo, name string) (bool, error) {
	b, err := c.branch(ctx, owner, repo, name)
	return b.Protected, err
}

func (c *glClient) branchExists(ctx context.Context, owner, repo, name string) (bool, error) {
	_, err := c.branch(ctx, owner, repo, name)
	var ge *ghError
	if errors.As(err, &ge) && ge.Status == 404 {
		return false, nil
	}
	return err == nil, err
}

func (c *glClient) defaultHead(ctx context.Context, owner, repo, name string) (string, error) {
	if name == "" {
		d, err := c.repoDefault(ctx, owner, repo)
		if err != nil {
			return "", err
		}
		name = d
	}
	if name == "" {
		return "", errors.New("the repository names no default branch")
	}
	b, err := c.branch(ctx, owner, repo, name)
	if err != nil {
		return "", err
	}
	if b.Commit.ID == "" {
		return "", errors.New("the branch names no commit")
	}
	return b.Commit.ID, nil
}

func (c *glClient) searchCode(ctx context.Context, owner, repo, term string) ([]ghCodeHit, error) {
	pp, err := c.projectPath(ctx, owner, repo)
	if err != nil {
		return nil, err
	}
	var hits []struct {
		Path string `json:"path"`
	}
	q := url.Values{"scope": {"blobs"}, "search": {term}, "per_page": {"8"}}
	if err := c.get(ctx, pp+"/search", q, &hits); err != nil {
		return nil, err
	}
	out := make([]ghCodeHit, 0, len(hits))
	for _, h := range hits {
		out = append(out, ghCodeHit{Path: h.Path})
	}
	return out, nil
}

func (c *glClient) fileAt(ctx context.Context, owner, repo, filePath, sha string) (ghBlob, bool, error) {
	pp, err := c.projectPath(ctx, owner, repo)
	if err != nil {
		return ghBlob{}, false, err
	}
	var r struct {
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
		BlobID   string `json:"blob_id"`
		Size     int    `json:"size"`
	}
	if err := c.get(ctx, pp+"/repository/files/"+url.PathEscape(filePath), url.Values{"ref": {sha}}, &r); err != nil {
		var ge *ghError
		if errors.As(err, &ge) && ge.Status == 404 {
			return ghBlob{}, false, nil
		}
		return ghBlob{}, false, err
	}
	if r.Encoding != "base64" || r.Size > defectMaxFileBytes {
		return ghBlob{}, false, nil
	}
	raw, err := base64.StdEncoding.DecodeString(r.Content)
	if err != nil {
		return ghBlob{}, false, nil
	}
	return ghBlob{Path: filePath, SHA: r.BlobID, Text: string(raw)}, true, nil
}

// dirAt mirrors the GitHub listing: files only, non-test .go files, at most 20.
func (c *glClient) dirAt(ctx context.Context, owner, repo, dir, sha string) ([]string, error) {
	pp, err := c.projectPath(ctx, owner, repo)
	if err != nil {
		return nil, err
	}
	q := url.Values{"ref": {sha}, "per_page": {"100"}}
	if dir != "" && dir != "." {
		q.Set("path", dir)
	}
	var entries []struct {
		Type string `json:"type"`
		Name string `json:"name"`
		Path string `json:"path"`
	}
	if err := c.get(ctx, pp+"/repository/tree", q, &entries); err != nil {
		var ge *ghError
		if errors.As(err, &ge) && ge.Status == 404 {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.Type != "blob" || !strings.HasSuffix(e.Name, ".go") || strings.HasSuffix(e.Name, "_test.go") {
			continue
		}
		out = append(out, e.Path)
		if len(out) >= unitDirMax {
			break
		}
	}
	return out, nil
}

// ---------------------------------------------------------------- notes and reviews

type glNote struct {
	ID     int64  `json:"id"`
	Body   string `json:"body"`
	System bool   `json:"system"`
	Author struct {
		Username string `json:"username"`
	} `json:"author"`
}

// notes reads a merge request's notes, at most glMaxNotePages pages; past the
// cap the read is a transient error (today's error path).
func (c *glClient) notes(ctx context.Context, owner, repo string, n int) ([]glNote, error) {
	pp, err := c.projectPath(ctx, owner, repo)
	if err != nil {
		return nil, err
	}
	var all []glNote
	for page := 1; page <= glMaxNotePages; page++ {
		var ns []glNote
		q := url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}, "sort": {"asc"}}
		if err := c.get(ctx, pp+"/merge_requests/"+strconv.Itoa(n)+"/notes", q, &ns); err != nil {
			return nil, err
		}
		for _, x := range ns {
			if !x.System {
				all = append(all, x)
			}
		}
		if len(ns) < 100 {
			return all, nil
		}
	}
	return nil, &ghError{Status: 503}
}

func (c *glClient) issueComments(ctx context.Context, owner, repo string, n int) ([]ghIssueComment, error) {
	ns, err := c.notes(ctx, owner, repo, n)
	if err != nil {
		return nil, err
	}
	out := make([]ghIssueComment, 0, len(ns))
	for _, x := range ns {
		var ic ghIssueComment
		ic.ID, ic.Body, ic.User.Login = x.ID, x.Body, glLoginPrefix+x.Author.Username
		out = append(out, ic)
	}
	return out, nil
}

// pullReviews is the notes as reviews: author and body only, for the marker check.
func (c *glClient) pullReviews(ctx context.Context, owner, repo string, n int) ([]ghReviewRead, error) {
	ns, err := c.notes(ctx, owner, repo, n)
	if err != nil {
		return nil, err
	}
	out := make([]ghReviewRead, 0, len(ns))
	for _, x := range ns {
		var r ghReviewRead
		r.ID, r.Body, r.State, r.User.Login = x.ID, x.Body, "COMMENTED", glLoginPrefix+x.Author.Username
		out = append(out, r)
	}
	return out, nil
}

// postReview is advisory (D-114): COMMENT is a note, REQUEST_CHANGES an
// unresolved thread. GAOS never approves, resolves or merges.
func (c *glClient) postReview(ctx context.Context, owner, repo string, n int, body, event string) error {
	if event != ghEventComment && event != ghEventRequestChanges {
		return fmt.Errorf("refused review event %q", event)
	}
	pp, err := c.projectPath(ctx, owner, repo)
	if err != nil {
		return err
	}
	kind := "/notes"
	if event == ghEventRequestChanges {
		kind = "/discussions"
	}
	_, _, err = c.do(ctx, http.MethodPost, pp+"/merge_requests/"+strconv.Itoa(n)+kind, nil,
		map[string]string{"body": glSafeBody(body)})
	return err
}

// postReviewAt posts only while the merge request's head is still commitID: a
// moved head answers 422, the reviewer's stale-review path (D-112 §4.6).
func (c *glClient) postReviewAt(ctx context.Context, owner, repo string, n int, body, event, commitID string) error {
	mr, _, err := c.mergeRequest(ctx, owner, repo, n)
	if err != nil {
		return err
	}
	if commitID != "" && !strings.EqualFold(mr.SHA, commitID) {
		return &ghError{Status: http.StatusUnprocessableEntity}
	}
	return c.postReview(ctx, owner, repo, n, body, event)
}

func (c *glClient) postComment(ctx context.Context, owner, repo string, n int, body string) error {
	pp, err := c.projectPath(ctx, owner, repo)
	if err != nil {
		return err
	}
	_, _, err = c.do(ctx, http.MethodPost, pp+"/merge_requests/"+strconv.Itoa(n)+"/notes", nil,
		map[string]string{"body": glSafeBody(body)})
	return err
}

// ---------------------------------------------------------------- glSafeBody

var (
	glMentionRe = regexp.MustCompile(`@([A-Za-z0-9_])`)
	glClosingRe = regexp.MustCompile(`(?i)\b(close[sd]?|closing|fix(?:e[sd])?|fixing|resolve[sd]?|resolving|implement(?:s|ed|ing)?)(:?\s+)([A-Za-z0-9_./-]*)#(\d)`)
)

// glSafeBody neutralises what GitLab acts on in text GAOS sends (D-114, A7):
// quick actions (a line whose first character is "/"), mentions, and closing
// keywords followed by an issue reference. The text still reads the same.
func glSafeBody(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimLeft(l, " \t"), "/") {
			lines[i] = "`​` " + l
		}
	}
	s = strings.Join(lines, "\n")
	s = glMentionRe.ReplaceAllString(s, "&#64;$1")
	s = glClosingRe.ReplaceAllString(s, "$1$2$3​#$4")
	return s
}

// glProjectFacts is what the link check reads of a project (D-127).
type glProjectFacts struct {
	ID                int64  `json:"id"`
	PathWithNamespace string `json:"path_with_namespace"`
	Visibility        string `json:"visibility"`
	Permissions       struct {
		ProjectAccess *struct {
			AccessLevel int `json:"access_level"`
		} `json:"project_access"`
		GroupAccess *struct {
			AccessLevel int `json:"access_level"`
		} `json:"group_access"`
	} `json:"permissions"`
}

// writeAccess is Developer (30) or more on the larger level shown; both absent is unknown:
// membership inherited from a parent group or a share is not shown there.
func (p glProjectFacts) writeAccess() writeAccess {
	lvl, seen := 0, false
	for _, a := range []*struct {
		AccessLevel int `json:"access_level"`
	}{p.Permissions.ProjectAccess, p.Permissions.GroupAccess} {
		if a != nil {
			seen = true
			lvl = max(lvl, a.AccessLevel)
		}
	}
	switch {
	case !seen:
		return writeUnknown
	case lvl >= 30:
		return writeYes
	}
	return writeNo
}

// projectFacts reads GET /projects/{path}, the whole path one escaped segment. Unlike projectID
// it writes no cache and no pin: before a link no product lists the entry.
func (c *glClient) projectFacts(ctx context.Context, path string) (glProjectFacts, error) {
	var p glProjectFacts
	if err := c.get(ctx, "/projects/"+url.PathEscape(path), nil, &p); err != nil {
		return glProjectFacts{}, err
	}
	return p, nil
}

// forget evicts the entry's cached project id (D-127: an unlink clears the pin).
func (c *glClient) forget(entry string) {
	c.mu.Lock()
	delete(c.ids, strings.ToLower(entry))
	c.mu.Unlock()
}
