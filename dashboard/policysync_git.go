package main

// The two forge clients of the policy-sync worker (docs/designs/policy-sync-worker.md §5): a GitHub
// one for golang-coding-policy and a Gitea one for the documentation repository, behind one small interface so the
// orchestrator (policysync.go) is tested against an in-memory repository and these two against httptest
// fakes. Standard library only.
//
// What they share, on purpose: every call has a deadline, a response body is read up to a cap and never
// copied into an error, a redirect is refused, the token is read from its file when the client is made
// (once per worker run) and only ever goes into the Authorization header. An error says the operation
// and the HTTP status, nothing the server sent back and nothing about the credential.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"
)

const (
	psCallTimeout = 20 * time.Second
	psMaxBody     = 8 << 20
)

// psPR is a pull request the worker opened or adopted.
type psPR struct {
	Number int
	URL    string
}

// psRepo is the whole surface the orchestrator uses on a forge. All paths are repository-relative;
// "ref" is a branch name.
type psRepo interface {
	Label() string
	BranchHead(ctx context.Context, branch string) (string, error)
	ReadFile(ctx context.Context, ref, path string) (content string, found bool, err error)
	BranchExists(ctx context.Context, branch string) (bool, error)
	CreateBranch(ctx context.Context, branch, fromBranch, fromSHA string) error
	WriteFile(ctx context.Context, branch, path, content, message string) error
	OpenPR(ctx context.Context, head string) (psPR, bool, error)
	CreatePR(ctx context.Context, title, body, head, base string) (psPR, error)
	ClosePR(ctx context.Context, n int) error
	MergePR(ctx context.Context, n int, title string) error
	DeleteBranch(ctx context.Context, branch string) error
}

// psError is a failed forge call. transient says a later attempt may succeed (a network error, a 5xx,
// a 429, or the 405/409 a merge answers while the base moves); everything else is permanent.
type psError struct {
	Op        string
	Status    int
	transient bool
}

func (e *psError) Error() string {
	if e.Status == 0 {
		return e.Op + ": the request failed"
	}
	return fmt.Sprintf("%s: HTTP %d", e.Op, e.Status)
}

func psIsTransient(err error) bool {
	var pe *psError
	if errors.As(err, &pe) {
		return pe.transient
	}
	return true // an unclassified failure (a timeout, a reset) is worth another attempt
}

// psHTTP is the shared transport: no redirects, a deadline per call, a capped body, and optionally a
// dial-time refusal of loopback, private, link-local and shared-address hosts (SSRF), which the tests
// switch off to reach an httptest server.
type psHTTP struct {
	hc    *http.Client
	token string
	auth  string // "Bearer" or "token"
	extra map[string]string
}

func newPSHTTP(token, scheme string, allowPrivate bool) *psHTTP {
	d := &net.Dialer{Timeout: 10 * time.Second}
	if !allowPrivate {
		d.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip != nil && psPrivateIP(ip) {
				return errors.New("the address is not public")
			}
			return nil
		}
	}
	tr := &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second,
		ResponseHeaderTimeout: psCallTimeout, DisableKeepAlives: true}
	return &psHTTP{
		hc: &http.Client{Transport: tr, Timeout: psCallTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		token: token, auth: scheme,
	}
}

func psPrivateIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast() {
		return true
	}
	if v4 := ip.To4(); v4 != nil && v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
		return true // 100.64.0.0/10, shared address space
	}
	return false
}

// do sends one request. A status of 400 or more becomes a psError with the operation name only.
func (h *psHTTP) do(ctx context.Context, op, method, u string, in any, out any, okStatus ...int) (int, error) {
	var rd io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return 0, &psError{Op: op}
		}
		rd = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(ctx, psCallTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return 0, &psError{Op: op}
	}
	req.Header.Set("Authorization", h.auth+" "+h.token)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range h.extra {
		req.Header.Set(k, v)
	}
	resp, err := h.hc.Do(req)
	if err != nil {
		return 0, &psError{Op: op, transient: true}
	}
	defer resp.Body.Close()
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, psMaxBody))
	if rerr != nil {
		return resp.StatusCode, &psError{Op: op, Status: resp.StatusCode, transient: true}
	}
	ok := resp.StatusCode >= 200 && resp.StatusCode < 300
	for _, s := range okStatus {
		ok = ok || resp.StatusCode == s
	}
	if !ok {
		st := resp.StatusCode
		return st, &psError{Op: op, Status: st, transient: st >= 500 || st == 429 || st == 408 ||
			(method == http.MethodPut || method == http.MethodPost) && (st == 405 || st == 409)}
	}
	if out != nil && len(body) > 0 {
		if err := json.Unmarshal(body, out); err != nil {
			return resp.StatusCode, &psError{Op: op, Status: resp.StatusCode}
		}
	}
	return resp.StatusCode, nil
}

// psIdentity is the bot author of a commit.
type psIdentity struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

func psIdentityFromEnv() psIdentity {
	id := psIdentity{Name: strings.TrimSpace(os.Getenv("GAOS_POLICY_SYNC_COMMITTER_NAME")),
		Email: strings.TrimSpace(os.Getenv("GAOS_POLICY_SYNC_COMMITTER_EMAIL"))}
	if id.Name == "" {
		id.Name = "GAOS policy sync"
	}
	if id.Email == "" {
		id.Email = "gaos-policy-sync@noreply.invalid"
	}
	return id
}

// psReadToken reads a token file when it is needed; an empty or unreadable file is an error that
// names the setting, never the value.
func psReadToken(path, what string) (string, error) {
	if path == "" {
		return "", errors.New(what + " is not set")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", errors.New(what + " cannot be read")
	}
	tok := strings.TrimSpace(string(b))
	if tok == "" {
		return "", errors.New(what + " is empty")
	}
	return tok, nil
}

func b64decode(s string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.NewReplacer("\n", "", "\r", "").Replace(s))
	return string(raw), err
}

// ---------------------------------------------------------------- GitHub

type psGitHub struct {
	h           *psHTTP
	base        string // https://api.github.com
	owner, repo string
	id          psIdentity
}

func newPSGitHub(base, ownerRepo, token string, id psIdentity, allowPrivate bool) (*psGitHub, error) {
	o, r, ok := strings.Cut(ownerRepo, "/")
	if !ok || o == "" || r == "" || strings.ContainsAny(ownerRepo, " :@\\") || strings.Count(ownerRepo, "/") != 1 {
		return nil, errors.New("GAOS_POLICY_SYNC_GITHUB_REPO is owner/repo")
	}
	h := newPSHTTP(token, "Bearer", allowPrivate)
	h.extra = map[string]string{"X-GitHub-Api-Version": "2022-11-28", "Accept": "application/vnd.github+json"}
	return &psGitHub{h: h, base: strings.TrimRight(base, "/"), owner: o, repo: r, id: id}, nil
}

func (g *psGitHub) Label() string { return g.owner + "/" + g.repo }
func (g *psGitHub) u(p string) string {
	return fmt.Sprintf("%s/repos/%s/%s%s", g.base, url.PathEscape(g.owner), url.PathEscape(g.repo), p)
}

func (g *psGitHub) BranchHead(ctx context.Context, branch string) (string, error) {
	var r struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if _, err := g.h.do(ctx, "github branch head", http.MethodGet, g.u("/git/ref/heads/"+escPath(branch)), nil, &r); err != nil {
		return "", err
	}
	if r.Object.SHA == "" {
		return "", &psError{Op: "github branch head"}
	}
	return r.Object.SHA, nil
}

func (g *psGitHub) contents(ctx context.Context, ref, p string) (sha, content string, found bool, err error) {
	var r struct {
		SHA      string `json:"sha"`
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
		Type     string `json:"type"`
	}
	st, err := g.h.do(ctx, "github read file", http.MethodGet, g.u("/contents/"+escPath(p)+"?ref="+url.QueryEscape(ref)), nil, &r, 404)
	if st == 404 {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	if r.Type != "" && r.Type != "file" || r.Encoding != "base64" {
		return "", "", false, &psError{Op: "github read file"}
	}
	c, derr := b64decode(r.Content)
	if derr != nil {
		return "", "", false, &psError{Op: "github read file"}
	}
	return r.SHA, c, true, nil
}

func (g *psGitHub) ReadFile(ctx context.Context, ref, p string) (string, bool, error) {
	_, c, found, err := g.contents(ctx, ref, p)
	return c, found, err
}

func (g *psGitHub) BranchExists(ctx context.Context, branch string) (bool, error) {
	st, err := g.h.do(ctx, "github branch exists", http.MethodGet, g.u("/git/ref/heads/"+escPath(branch)), nil, nil, 404)
	if st == 404 {
		return false, nil
	}
	return err == nil, err
}

func (g *psGitHub) CreateBranch(ctx context.Context, branch, _, fromSHA string) error {
	_, err := g.h.do(ctx, "github create branch", http.MethodPost, g.u("/git/refs"),
		map[string]string{"ref": "refs/heads/" + branch, "sha": fromSHA}, nil)
	return err
}

func (g *psGitHub) WriteFile(ctx context.Context, branch, p, content, message string) error {
	sha, _, found, err := g.contents(ctx, branch, p)
	if err != nil {
		return err
	}
	body := map[string]any{"message": message, "content": base64.StdEncoding.EncodeToString([]byte(content)),
		"branch": branch, "committer": g.id, "author": g.id}
	if found {
		body["sha"] = sha
	}
	_, err = g.h.do(ctx, "github write file", http.MethodPut, g.u("/contents/"+escPath(p)), body, nil)
	return err
}

func (g *psGitHub) OpenPR(ctx context.Context, head string) (psPR, bool, error) {
	var l []struct {
		Number int    `json:"number"`
		URL    string `json:"html_url"`
	}
	q := url.Values{"state": {"open"}, "head": {g.owner + ":" + head}}
	if _, err := g.h.do(ctx, "github find pr", http.MethodGet, g.u("/pulls?"+q.Encode()), nil, &l); err != nil {
		return psPR{}, false, err
	}
	if len(l) == 0 {
		return psPR{}, false, nil
	}
	return psPR{l[0].Number, l[0].URL}, true, nil
}

func (g *psGitHub) CreatePR(ctx context.Context, title, body, head, base string) (psPR, error) {
	var r struct {
		Number int    `json:"number"`
		URL    string `json:"html_url"`
	}
	_, err := g.h.do(ctx, "github create pr", http.MethodPost, g.u("/pulls"),
		map[string]string{"title": title, "body": body, "head": head, "base": base}, &r)
	return psPR{r.Number, r.URL}, err
}

func (g *psGitHub) ClosePR(ctx context.Context, n int) error {
	_, err := g.h.do(ctx, "github close pr", http.MethodPatch, g.u(fmt.Sprintf("/pulls/%d", n)), map[string]string{"state": "closed"}, nil)
	return err
}

func (g *psGitHub) MergePR(ctx context.Context, n int, title string) error {
	_, err := g.h.do(ctx, "github merge pr", http.MethodPut, g.u(fmt.Sprintf("/pulls/%d/merge", n)),
		map[string]string{"merge_method": "merge", "commit_title": title}, nil)
	return err
}

func (g *psGitHub) DeleteBranch(ctx context.Context, branch string) error {
	st, err := g.h.do(ctx, "github delete branch", http.MethodDelete, g.u("/git/refs/heads/"+escPath(branch)), nil, nil, 404, 422)
	if st == 404 || st == 422 {
		return nil
	}
	return err
}

// ---------------------------------------------------------------- Gitea

type psGitea struct {
	h           *psHTTP
	base        string // https://host/gitea (no trailing slash, no /api/v1)
	owner, repo string
	id          psIdentity
}

// validPSGiteaURL accepts an https URL with a host and no credentials, query or fragment. allowHTTP is
// for tests only; there is no environment switch for plain http.
func validPSGiteaURL(raw string, allowHTTP bool) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("GAOS_POLICY_SYNC_GITEA_URL is an https URL with a host and no credentials, query or fragment")
	}
	if u.Scheme != "https" && !(allowHTTP && u.Scheme == "http") {
		return "", errors.New("GAOS_POLICY_SYNC_GITEA_URL must be https")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func newPSGitea(base, ownerRepo, token string, id psIdentity, allowPrivate bool) (*psGitea, error) {
	b, err := validPSGiteaURL(base, allowPrivate)
	if err != nil {
		return nil, err
	}
	o, r, ok := strings.Cut(ownerRepo, "/")
	if !ok || o == "" || r == "" || strings.ContainsAny(ownerRepo, " :@\\") || strings.Count(ownerRepo, "/") != 1 {
		return nil, errors.New("GAOS_POLICY_SYNC_GITEA_REPO is owner/repo")
	}
	return &psGitea{h: newPSHTTP(token, "token", allowPrivate), base: b, owner: o, repo: r, id: id}, nil
}

func (g *psGitea) Label() string { return g.owner + "/" + g.repo }
func (g *psGitea) u(p string) string {
	return fmt.Sprintf("%s/api/v1/repos/%s/%s%s", g.base, url.PathEscape(g.owner), url.PathEscape(g.repo), p)
}

func (g *psGitea) BranchHead(ctx context.Context, branch string) (string, error) {
	var r struct {
		Commit struct {
			ID string `json:"id"`
		} `json:"commit"`
	}
	if _, err := g.h.do(ctx, "gitea branch head", http.MethodGet, g.u("/branches/"+escPath(branch)), nil, &r); err != nil {
		return "", err
	}
	if r.Commit.ID == "" {
		return "", &psError{Op: "gitea branch head"}
	}
	return r.Commit.ID, nil
}

func (g *psGitea) contents(ctx context.Context, ref, p string) (sha, content string, found bool, err error) {
	var r struct {
		SHA      string `json:"sha"`
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
		Type     string `json:"type"`
	}
	st, err := g.h.do(ctx, "gitea read file", http.MethodGet, g.u("/contents/"+escPath(p)+"?ref="+url.QueryEscape(ref)), nil, &r, 404)
	if st == 404 {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	if r.Type != "" && r.Type != "file" || r.Encoding != "base64" {
		return "", "", false, &psError{Op: "gitea read file"}
	}
	c, derr := b64decode(r.Content)
	if derr != nil {
		return "", "", false, &psError{Op: "gitea read file"}
	}
	return r.SHA, c, true, nil
}

func (g *psGitea) ReadFile(ctx context.Context, ref, p string) (string, bool, error) {
	_, c, found, err := g.contents(ctx, ref, p)
	return c, found, err
}

func (g *psGitea) BranchExists(ctx context.Context, branch string) (bool, error) {
	st, err := g.h.do(ctx, "gitea branch exists", http.MethodGet, g.u("/branches/"+escPath(branch)), nil, nil, 404)
	if st == 404 {
		return false, nil
	}
	return err == nil, err
}

func (g *psGitea) CreateBranch(ctx context.Context, branch, fromBranch, _ string) error {
	_, err := g.h.do(ctx, "gitea create branch", http.MethodPost, g.u("/branches"),
		map[string]string{"new_branch_name": branch, "old_branch_name": fromBranch, "old_ref_name": fromBranch}, nil)
	return err
}

func (g *psGitea) WriteFile(ctx context.Context, branch, p, content, message string) error {
	sha, _, found, err := g.contents(ctx, branch, p)
	if err != nil {
		return err
	}
	if !found {
		return &psError{Op: "gitea write file", Status: 404}
	}
	body := map[string]any{"message": message, "content": base64.StdEncoding.EncodeToString([]byte(content)),
		"branch": branch, "sha": sha, "committer": g.id, "author": g.id}
	_, err = g.h.do(ctx, "gitea write file", http.MethodPut, g.u("/contents/"+escPath(p)), body, nil)
	return err
}

func (g *psGitea) OpenPR(ctx context.Context, head string) (psPR, bool, error) {
	var l []struct {
		Number int    `json:"number"`
		URL    string `json:"html_url"`
		Head   struct {
			Ref string `json:"ref"`
		} `json:"head"`
	}
	if _, err := g.h.do(ctx, "gitea find pr", http.MethodGet, g.u("/pulls?state=open&limit=50"), nil, &l); err != nil {
		return psPR{}, false, err
	}
	for _, p := range l {
		if p.Head.Ref == head {
			return psPR{p.Number, p.URL}, true, nil
		}
	}
	return psPR{}, false, nil
}

func (g *psGitea) CreatePR(ctx context.Context, title, body, head, base string) (psPR, error) {
	var r struct {
		Number int    `json:"number"`
		URL    string `json:"html_url"`
	}
	_, err := g.h.do(ctx, "gitea create pr", http.MethodPost, g.u("/pulls"),
		map[string]string{"title": title, "body": body, "head": head, "base": base}, &r)
	return psPR{r.Number, r.URL}, err
}

func (g *psGitea) ClosePR(ctx context.Context, n int) error {
	_, err := g.h.do(ctx, "gitea close pr", http.MethodPatch, g.u(fmt.Sprintf("/pulls/%d", n)), map[string]string{"state": "closed"}, nil)
	return err
}

func (g *psGitea) MergePR(ctx context.Context, n int, title string) error {
	_, err := g.h.do(ctx, "gitea merge pr", http.MethodPost, g.u(fmt.Sprintf("/pulls/%d/merge", n)),
		map[string]string{"Do": "merge", "MergeTitleField": title}, nil)
	return err
}

func (g *psGitea) DeleteBranch(ctx context.Context, branch string) error {
	st, err := g.h.do(ctx, "gitea delete branch", http.MethodDelete, g.u("/branches/"+escPath(branch)), nil, nil, 404)
	if st == 404 {
		return nil
	}
	return err
}
