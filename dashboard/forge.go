package main

// Per-repo forge resolution (D-113, docs/designs/gitlab-forge.md §4.2).
//
// Every holder of a forge client keeps its narrow interface type (prSource,
// prPoster, codeSource, …). main.go fills those fields with a *forges router,
// which sends each call to the client of the repository's forge: GitHub, or
// the one configured GitLab host (reads D-114, writes D-115).

import (
	"context"
	"errors"
)

// errNoForge is the answer of a call for a repository whose forge has no client.
var errNoForge = errors.New("no forge client is configured for this repository")

// errFileAbsent is fileEntry's answer for a path that is not there.
var errFileAbsent = errors.New("the file is not there")

// forges is the router. A nil field means that forge or token is not configured.
type forges struct {
	gh  *ghClient // the review token's client
	ghw *ghWriter // the write token's client
	gl  *glClient // the GitLab review token's client (D-114)
	glw *glWriter // the GitLab write token's client (D-115)
}

// withGitLab adds the GitLab client; a nil router becomes one when gl is set.
func (f *forges) withGitLab(gl *glClient) *forges {
	if gl == nil {
		return f
	}
	if f == nil {
		return &forges{gl: gl}
	}
	f.gl = gl
	return f
}

// withGitLabWriter adds the GitLab write client (D-115); a nil router becomes one when glw is set.
func (f *forges) withGitLabWriter(glw *glWriter) *forges {
	if glw == nil {
		return f
	}
	if f == nil {
		return &forges{glw: glw}
	}
	f.glw = glw
	return f
}

// glFor routes a GitLab entry: isGL is true for a GitLab entry, with
// errNoForge when no GitLab client is configured. The review client reads
// first; a router that holds only the write client reads with it.
func (f *forges) glFor(owner, repo string) (*glClient, bool, error) {
	if forgeOf(owner, repo) != forgeGitLab {
		return nil, false, nil
	}
	switch {
	case f == nil:
	case f.gl != nil:
		return f.gl, true, nil
	case f.glw != nil:
		return f.glw.c, true, nil
	}
	return nil, true, errNoForge
}

// gitlab is the GitLab review client; nil when it is not configured.
func (f *forges) gitlab() *glClient {
	if f == nil {
		return nil
	}
	return f.gl
}

// newForges returns nil when no client is configured, so a holder that is
// assigned the result stays a literal nil.
func newForges(gh *ghClient, ghw *ghWriter) *forges {
	if gh == nil && ghw == nil {
		return nil
	}
	return &forges{gh: gh, ghw: ghw}
}

// forgeOf is the forge of an owner/repo pair. An entry that does not parse is
// GitHub's, as every entry was before (the GitHub client refuses it itself).
func forgeOf(owner, repo string) string {
	if ref, ok := parseRepo(owner + "/" + repo); ok {
		return ref.Forge
	}
	return forgeGitHub
}

func forgeOfEntry(entry string) string {
	if ref, ok := parseRepo(entry); ok {
		return ref.Forge
	}
	return forgeGitHub
}

// has reports a read client for the entry's forge: the review token's, or the
// write token's when that is the only one (its reads are a subset).
func (f *forges) has(entry string) bool {
	if f == nil {
		return false
	}
	if forgeOfEntry(entry) == forgeGitLab {
		return f.gl != nil || f.glw != nil
	}
	return f.gh != nil || f.ghw != nil
}

// hasWrite reports a write client for the entry's forge.
func (f *forges) hasWrite(entry string) bool {
	if f == nil {
		return false
	}
	if forgeOfEntry(entry) == forgeGitLab {
		return f.glw != nil
	}
	return f.ghw != nil
}

// github is the GitHub review client, for calls that exist only there (the unit
// checks' workflow runs); nil when it is not configured.
func (f *forges) github() *ghClient {
	if f == nil {
		return nil
	}
	return f.gh
}

// forgeHas is the per-repo form of a holder's nil check: false for a nil
// holder, the router's answer for a *forges, and true for anything else (a test
// fake, by pointer or by value), which is the meaning "non-nil" had before.
// No reflection: a fake passed by value must not panic.
func forgeHas(x any, entry string) bool {
	if x == nil {
		return false
	}
	if f, ok := x.(*forges); ok {
		return f != nil && f.has(entry)
	}
	if r, ok := x.(interface{ has(string) bool }); ok {
		return r.has(entry)
	}
	return true
}

// forgeHasWrite is forgeHas for a write holder.
func forgeHasWrite(x any, entry string) bool {
	if x == nil {
		return false
	}
	if f, ok := x.(*forges); ok {
		return f != nil && f.hasWrite(entry)
	}
	if r, ok := x.(interface{ hasWrite(string) bool }); ok {
		return r.hasWrite(entry)
	}
	return true
}

// ---------------------------------------------------------------- routing

// rc is the GitHub read client for a repository, or errNoForge.
func (f *forges) rc(owner, repo string) (*ghClient, error) {
	if f == nil || f.gh == nil || forgeOf(owner, repo) != forgeGitHub {
		return nil, errNoForge
	}
	return f.gh, nil
}

// wfor is the write client of the repository's forge, or errNoForge (D-115).
func (f *forges) wfor(owner, repo string) (forgeWriter, error) {
	if forgeOf(owner, repo) == forgeGitLab {
		if f == nil || f.glw == nil {
			return nil, errNoForge
		}
		return f.glw, nil
	}
	w, err := f.wc(owner, repo)
	if err != nil {
		return nil, err
	}
	return w, nil
}

// wc is the GitHub write client for a repository, or errNoForge.
func (f *forges) wc(owner, repo string) (*ghWriter, error) {
	if f == nil || f.ghw == nil || forgeOf(owner, repo) != forgeGitHub {
		return nil, errNoForge
	}
	return f.ghw, nil
}

// readers that the write client also offers: the review client first, else the
// write client.
type ghSharedReads interface {
	pullRequest(ctx context.Context, owner, repo string, n int) (ghPR, error)
	pullFiles(ctx context.Context, owner, repo string, n int) ([]ghFile, error)
	repoDefault(ctx context.Context, owner, repo string) (string, error)
	branchProtected(ctx context.Context, owner, repo, branch string) (bool, error)
	issueComments(ctx context.Context, owner, repo string, n int) ([]ghIssueComment, error)
	selfLogin(ctx context.Context) (string, error)
}

func (f *forges) shared(owner, repo string) (ghSharedReads, error) {
	if c, err := f.rc(owner, repo); err == nil {
		return c, nil
	}
	if w, err := f.wc(owner, repo); err == nil {
		return w, nil
	}
	return nil, errNoForge
}

// ---------------------------------------------------------------- reads (forgeReader)

// forgeReader is the union of the read methods the holders call (§4.2).
type forgeReader interface {
	pullRequest(ctx context.Context, owner, repo string, n int) (ghPR, error)
	pullFiles(ctx context.Context, owner, repo string, n int) ([]ghFile, error)
	pullCommitAuthors(ctx context.Context, owner, repo string, n int) ([]string, error)
	commitAuthor(ctx context.Context, owner, repo, sha string) (string, error)
	pullState(ctx context.Context, owner, repo string, n int) (ghPRState, error)
	selfLogin(ctx context.Context) (string, error)
	repoDefault(ctx context.Context, owner, repo string) (string, error)
	branchProtected(ctx context.Context, owner, repo, branch string) (bool, error)
	branchExists(ctx context.Context, owner, repo, name string) (bool, error)
	defaultHead(ctx context.Context, owner, repo, branch string) (string, error)
	searchCode(ctx context.Context, owner, repo, term string) ([]ghCodeHit, error)
	fileAt(ctx context.Context, owner, repo, filePath, sha string) (ghBlob, bool, error)
	dirAt(ctx context.Context, owner, repo, dir, sha string) ([]string, error)
	postReview(ctx context.Context, owner, repo string, n int, body, event string) error
	postComment(ctx context.Context, owner, repo string, n int, body string) error
	issueComments(ctx context.Context, owner, repo string, n int) ([]ghIssueComment, error)
	pullReviews(ctx context.Context, owner, repo string, n int) ([]ghReviewRead, error)
}

var _ forgeReader = (*forges)(nil)

func (f *forges) pullRequest(ctx context.Context, owner, repo string, n int) (ghPR, error) {
	if g, isGL, err := f.glFor(owner, repo); isGL {
		if err != nil {
			return ghPR{}, err
		}
		return g.pullRequest(ctx, owner, repo, n)
	}
	c, err := f.shared(owner, repo)
	if err != nil {
		return ghPR{}, err
	}
	return c.pullRequest(ctx, owner, repo, n)
}

func (f *forges) pullFiles(ctx context.Context, owner, repo string, n int) ([]ghFile, error) {
	if g, isGL, err := f.glFor(owner, repo); isGL {
		if err != nil {
			return nil, err
		}
		return g.pullFiles(ctx, owner, repo, n)
	}
	c, err := f.shared(owner, repo)
	if err != nil {
		return nil, err
	}
	return c.pullFiles(ctx, owner, repo, n)
}

func (f *forges) pullCommitAuthors(ctx context.Context, owner, repo string, n int) ([]string, error) {
	if g, isGL, err := f.glFor(owner, repo); isGL {
		if err != nil {
			return nil, err
		}
		return g.pullCommitAuthors(ctx, owner, repo, n)
	}
	c, err := f.rc(owner, repo)
	if err != nil {
		return nil, err
	}
	return c.pullCommitAuthors(ctx, owner, repo, n)
}

func (f *forges) commitAuthor(ctx context.Context, owner, repo, sha string) (string, error) {
	if g, isGL, err := f.glFor(owner, repo); isGL {
		if err != nil {
			return "", err
		}
		return g.commitAuthor(ctx, owner, repo, sha)
	}
	c, err := f.rc(owner, repo)
	if err != nil {
		return "", err
	}
	return c.commitAuthor(ctx, owner, repo, sha)
}

func (f *forges) pullState(ctx context.Context, owner, repo string, n int) (ghPRState, error) {
	if g, isGL, err := f.glFor(owner, repo); isGL {
		if err != nil {
			return ghPRState{}, err
		}
		return g.pullState(ctx, owner, repo, n)
	}
	c, err := f.rc(owner, repo)
	if err != nil {
		return ghPRState{}, err
	}
	return c.pullState(ctx, owner, repo, n)
}

// selfLoginFor is the login of the token that posts on the entry's forge.
func (f *forges) selfLoginFor(ctx context.Context, entry string) (string, error) {
	if forgeOfEntry(entry) == forgeGitLab {
		if f == nil || f.gl == nil {
			return "", errNoForge
		}
		return f.gl.selfLogin(ctx)
	}
	return f.selfLogin(ctx)
}

// checkGitLabProject is the Brain Town frame's project-id check (D-114).
func (f *forges) checkGitLabProject(ctx context.Context, owner, repo string, id int64) error {
	g, isGL, err := f.glFor(owner, repo)
	if !isGL {
		return nil
	}
	if err != nil {
		return err
	}
	return g.checkProject(ctx, owner, repo, id)
}

// selfLogin names no repository: it is the GitHub token's login.
func (f *forges) selfLogin(ctx context.Context) (string, error) {
	switch {
	case f == nil:
		return "", errNoForge
	case f.gh != nil:
		return f.gh.selfLogin(ctx)
	case f.ghw != nil:
		return f.ghw.selfLogin(ctx)
	}
	return "", errNoForge
}

func (f *forges) repoDefault(ctx context.Context, owner, repo string) (string, error) {
	if g, isGL, err := f.glFor(owner, repo); isGL {
		if err != nil {
			return "", err
		}
		return g.repoDefault(ctx, owner, repo)
	}
	c, err := f.shared(owner, repo)
	if err != nil {
		return "", err
	}
	return c.repoDefault(ctx, owner, repo)
}

func (f *forges) branchProtected(ctx context.Context, owner, repo, branch string) (bool, error) {
	if g, isGL, err := f.glFor(owner, repo); isGL {
		if err != nil {
			return false, err
		}
		return g.branchProtected(ctx, owner, repo, branch)
	}
	c, err := f.shared(owner, repo)
	if err != nil {
		return false, err
	}
	return c.branchProtected(ctx, owner, repo, branch)
}

func (f *forges) branchExists(ctx context.Context, owner, repo, name string) (bool, error) {
	if g, isGL, err := f.glFor(owner, repo); isGL {
		if err != nil {
			return false, err
		}
		return g.branchExists(ctx, owner, repo, name)
	}
	c, err := f.rc(owner, repo)
	if err != nil {
		return false, err
	}
	return c.branchExists(ctx, owner, repo, name)
}

func (f *forges) defaultHead(ctx context.Context, owner, repo, branch string) (string, error) {
	if g, isGL, err := f.glFor(owner, repo); isGL {
		if err != nil {
			return "", err
		}
		return g.defaultHead(ctx, owner, repo, branch)
	}
	c, err := f.rc(owner, repo)
	if err != nil {
		return "", err
	}
	return c.defaultHead(ctx, owner, repo, branch)
}

func (f *forges) searchCode(ctx context.Context, owner, repo, term string) ([]ghCodeHit, error) {
	if g, isGL, err := f.glFor(owner, repo); isGL {
		if err != nil {
			return nil, err
		}
		return g.searchCode(ctx, owner, repo, term)
	}
	c, err := f.rc(owner, repo)
	if err != nil {
		return nil, err
	}
	return c.searchCode(ctx, owner, repo, term)
}

func (f *forges) fileAt(ctx context.Context, owner, repo, filePath, sha string) (ghBlob, bool, error) {
	if g, isGL, err := f.glFor(owner, repo); isGL {
		if err != nil {
			return ghBlob{}, false, err
		}
		return g.fileAt(ctx, owner, repo, filePath, sha)
	}
	c, err := f.rc(owner, repo)
	if err != nil {
		return ghBlob{}, false, err
	}
	return c.fileAt(ctx, owner, repo, filePath, sha)
}

func (f *forges) dirAt(ctx context.Context, owner, repo, dir, sha string) ([]string, error) {
	if g, isGL, err := f.glFor(owner, repo); isGL {
		if err != nil {
			return nil, err
		}
		return g.dirAt(ctx, owner, repo, dir, sha)
	}
	c, err := f.rc(owner, repo)
	if err != nil {
		return nil, err
	}
	return c.dirAt(ctx, owner, repo, dir, sha)
}

func (f *forges) postReview(ctx context.Context, owner, repo string, n int, body, event string) error {
	if g, isGL, err := f.glFor(owner, repo); isGL {
		if err != nil {
			return err
		}
		return g.postReview(ctx, owner, repo, n, body, event)
	}
	c, err := f.rc(owner, repo)
	if err != nil {
		return err
	}
	return c.postReview(ctx, owner, repo, n, body, event)
}

// postReviewAt keeps the reviewer's pinned post (pinnedPoster, D-112 §4.6).
func (f *forges) postReviewAt(ctx context.Context, owner, repo string, n int, body, event, commitID string) error {
	if g, isGL, err := f.glFor(owner, repo); isGL {
		if err != nil {
			return err
		}
		return g.postReviewAt(ctx, owner, repo, n, body, event, commitID)
	}
	c, err := f.rc(owner, repo)
	if err != nil {
		return err
	}
	return c.postReviewAt(ctx, owner, repo, n, body, event, commitID)
}

// postReviewInline is GitHub's (D-148): GitLab keeps one note, and afterRun never asks it for more.
func (f *forges) postReviewInline(ctx context.Context, owner, repo string, n int, body, event, commitID string, comments []inlineComment) error {
	if _, isGL, _ := f.glFor(owner, repo); isGL {
		return errors.New("inline review comments are GitHub's only")
	}
	c, err := f.rc(owner, repo)
	if err != nil {
		return err
	}
	return c.postReviewInline(ctx, owner, repo, n, body, event, commitID, comments)
}

func (f *forges) postComment(ctx context.Context, owner, repo string, n int, body string) error {
	if g, isGL, err := f.glFor(owner, repo); isGL {
		if err != nil {
			return err
		}
		return g.postComment(ctx, owner, repo, n, body)
	}
	c, err := f.rc(owner, repo)
	if err != nil {
		return err
	}
	return c.postComment(ctx, owner, repo, n, body)
}

func (f *forges) issueComments(ctx context.Context, owner, repo string, n int) ([]ghIssueComment, error) {
	if g, isGL, err := f.glFor(owner, repo); isGL {
		if err != nil {
			return nil, err
		}
		return g.issueComments(ctx, owner, repo, n)
	}
	c, err := f.shared(owner, repo)
	if err != nil {
		return nil, err
	}
	return c.issueComments(ctx, owner, repo, n)
}

func (f *forges) pullReviews(ctx context.Context, owner, repo string, n int) ([]ghReviewRead, error) {
	if g, isGL, err := f.glFor(owner, repo); isGL {
		if err != nil {
			return nil, err
		}
		return g.pullReviews(ctx, owner, repo, n)
	}
	c, err := f.rc(owner, repo)
	if err != nil {
		return nil, err
	}
	return c.pullReviews(ctx, owner, repo, n)
}

// ---------------------------------------------------------------- writes (forgeWriter)

// FileChange is one file of a write.
type FileChange struct {
	Path    string
	Content string
	Mode    string // "" = 100644
	Delete  bool   // not supported by the GitHub write in this release
}

// FileWrite is one commit GAOS writes on a branch of its own (§4.5).
type FileWrite struct {
	Kind      string // "fix" | "catalog"
	Branch    string // "gaos/fix-…" | "gaos/catalog-…"
	ParentSHA string
	Message   string
	Trailer   string // fix: the defect key the adoption check reads (hasTrailer); catalog: the epic code, on GitLab only
	Dir       string // the repository's automation directory (D-116), "" for none: the step-0 guards read it
	Files     []FileChange
	Allowed   []string // catalog: the product's automation repositories (createCatalogRef)
}

const (
	writeKindFix     = "fix"
	writeKindCatalog = "catalog"
)

// forgeWriter is the write token's surface for the fix and catalog writes (§4.5).
type forgeWriter interface {
	head(ctx context.Context, owner, repo, override string) (branch, sha string, err error)
	refSHA(ctx context.Context, owner, repo, branch string) (string, bool, error)
	repoDefault(ctx context.Context, owner, repo string) (string, error)
	repoPrivate(ctx context.Context, owner, repo string) (bool, error)
	fileEntry(ctx context.Context, owner, repo, sha, path string) (ghTreeEntry, error)
	ciFiles(ctx context.Context, owner, repo, sha string) (kind string, files map[string]string, unreadable []string, err error)
	commitFiles(ctx context.Context, owner, repo string, w FileWrite) (sha string, created bool, err error)
	findPR(ctx context.Context, owner, repo, branch string) (int, string, bool, error)
	createPR(ctx context.Context, owner, repo, title, head, base, body string) (int, string, error)
	addLabels(ctx context.Context, owner, repo string, n int, labels []string) error
	addComment(ctx context.Context, owner, repo string, n int, body string) error
	closePR(ctx context.Context, owner, repo string, n int) error
	prState(ctx context.Context, owner, repo string, n int) (string, error)
	deleteRef(ctx context.Context, owner, repo, branch string) error
}

var (
	_ forgeWriter = (*forges)(nil)
	_ forgeWriter = (*ghWriter)(nil)
	_ forgeWriter = (*glWriter)(nil)
)

func (f *forges) head(ctx context.Context, owner, repo, override string) (string, string, error) {
	w, err := f.wfor(owner, repo)
	if err != nil {
		return "", "", err
	}
	return w.head(ctx, owner, repo, override)
}

func (f *forges) refSHA(ctx context.Context, owner, repo, branch string) (string, bool, error) {
	w, err := f.wfor(owner, repo)
	if err != nil {
		return "", false, err
	}
	return w.refSHA(ctx, owner, repo, branch)
}

func (f *forges) repoPrivate(ctx context.Context, owner, repo string) (bool, error) {
	w, err := f.wfor(owner, repo)
	if err != nil {
		return false, err
	}
	return w.repoPrivate(ctx, owner, repo)
}

func (f *forges) fileEntry(ctx context.Context, owner, repo, sha, path string) (ghTreeEntry, error) {
	w, err := f.wfor(owner, repo)
	if err != nil {
		return ghTreeEntry{}, err
	}
	return w.fileEntry(ctx, owner, repo, sha, path)
}

func (f *forges) ciFiles(ctx context.Context, owner, repo, sha string) (string, map[string]string, []string, error) {
	w, err := f.wfor(owner, repo)
	if err != nil {
		return "", nil, nil, err
	}
	return w.ciFiles(ctx, owner, repo, sha)
}

func (f *forges) commitFiles(ctx context.Context, owner, repo string, fw FileWrite) (string, bool, error) {
	w, err := f.wfor(owner, repo)
	if err != nil {
		return "", false, err
	}
	return w.commitFiles(ctx, owner, repo, fw)
}

func (f *forges) findPR(ctx context.Context, owner, repo, branch string) (int, string, bool, error) {
	w, err := f.wfor(owner, repo)
	if err != nil {
		return 0, "", false, err
	}
	return w.findPR(ctx, owner, repo, branch)
}

func (f *forges) createPR(ctx context.Context, owner, repo, title, head, base, body string) (int, string, error) {
	w, err := f.wfor(owner, repo)
	if err != nil {
		return 0, "", err
	}
	return w.createPR(ctx, owner, repo, title, head, base, body)
}

func (f *forges) addLabels(ctx context.Context, owner, repo string, n int, labels []string) error {
	w, err := f.wfor(owner, repo)
	if err != nil {
		return err
	}
	return w.addLabels(ctx, owner, repo, n, labels)
}

func (f *forges) addComment(ctx context.Context, owner, repo string, n int, body string) error {
	w, err := f.wfor(owner, repo)
	if err != nil {
		return err
	}
	return w.addComment(ctx, owner, repo, n, body)
}

func (f *forges) closePR(ctx context.Context, owner, repo string, n int) error {
	w, err := f.wfor(owner, repo)
	if err != nil {
		return err
	}
	return w.closePR(ctx, owner, repo, n)
}

func (f *forges) prState(ctx context.Context, owner, repo string, n int) (string, error) {
	w, err := f.wfor(owner, repo)
	if err != nil {
		return "", err
	}
	return w.prState(ctx, owner, repo, n)
}

func (f *forges) deleteRef(ctx context.Context, owner, repo, branch string) error {
	w, err := f.wfor(owner, repo)
	if err != nil {
		return err
	}
	return w.deleteRef(ctx, owner, repo, branch)
}
