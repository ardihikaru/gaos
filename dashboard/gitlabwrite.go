package main

// GitLab writes (D-115, docs/designs/gitlab-forge.md §4.5): the fix and catalog
// commits through the Commits API, the draft merge request around them, and the
// GitLab CI guard. The write token is its own project access token (Developer,
// scope api), held by its own client so its calls are traced as gitlab-write.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// glWriter is the GitLab write client: a glClient that holds the write token.
type glWriter struct{ c *glClient }

// newGLWriter builds the writer; nil when the configuration is unusable.
func newGLWriter(cfg glConfig, st glPinStore) *glWriter {
	c := newGLClientAs(cfg, st, "gitlab-write", "write")
	if c == nil {
		return nil
	}
	return &glWriter{c: c}
}

// catalogTrailer is the line a GitLab catalog commit carries, so a retry can
// adopt the branch it left (GitHub keeps today's message, D-115).
func catalogTrailer(code string) string { return "GAOS-Catalog: " + code }

const (
	ciFileKindGitLab = "gitlab-ci"
	glCIMaxFiles     = 10               // the CI files one resolution follows
	glCICacheTTL     = 10 * time.Minute // the QA classification's cached set
	glTreeMaxPages   = 20
)

// ---------------------------------------------------------------- reads the writes need

func (w *glWriter) head(ctx context.Context, owner, repo, override string) (string, string, error) {
	name := override
	if name == "" {
		d, err := w.c.repoDefault(ctx, owner, repo)
		if err != nil {
			return "", "", err
		}
		name = d
	}
	if name == "" {
		return "", "", errors.New("the repository names no default branch")
	}
	sha, found, err := w.refSHA(ctx, owner, repo, name)
	if err != nil {
		return "", "", err
	}
	if !found {
		return "", "", errors.New("the default branch names no commit")
	}
	return name, sha, nil
}

func (w *glWriter) refSHA(ctx context.Context, owner, repo, branch string) (string, bool, error) {
	b, err := w.c.branch(ctx, owner, repo, branch)
	var ge *ghError
	if errors.As(err, &ge) && ge.Status == http.StatusNotFound {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return b.Commit.ID, b.Commit.ID != "", nil
}

func (w *glWriter) repoDefault(ctx context.Context, owner, repo string) (string, error) {
	return w.c.repoDefault(ctx, owner, repo)
}

// repoPrivate is true only at visibility "private": an internal project is
// readable by every account of the instance (BR-67).
func (w *glWriter) repoPrivate(ctx context.Context, owner, repo string) (bool, error) {
	p, err := w.c.project(ctx, owner, repo)
	if err != nil {
		return false, err
	}
	return p.Visibility == "private", nil
}

// fileEntry looks a path up in the tree at sha: its mode, type and blob id.
func (w *glWriter) fileEntry(ctx context.Context, owner, repo, sha, filePath string) (ghTreeEntry, error) {
	pp, err := w.c.projectPath(ctx, owner, repo)
	if err != nil {
		return ghTreeEntry{}, err
	}
	dir, name := path.Split(strings.Trim(filePath, "/"))
	dir = strings.TrimSuffix(dir, "/")
	q := url.Values{"ref": {sha}, "per_page": {"100"}}
	if dir != "" {
		q.Set("path", dir)
	}
	for page := 1; page <= glTreeMaxPages; page++ {
		q.Set("page", strconv.Itoa(page))
		b, hdr, err := w.c.do(ctx, http.MethodGet, pp+"/repository/tree", q, nil)
		var ge *ghError
		if errors.As(err, &ge) && ge.Status == http.StatusNotFound {
			return ghTreeEntry{}, nil
		}
		if err != nil {
			return ghTreeEntry{}, err
		}
		var entries []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Type string `json:"type"`
			Mode string `json:"mode"`
		}
		if err := json.Unmarshal(b, &entries); err != nil {
			return ghTreeEntry{}, err
		}
		for _, e := range entries {
			if e.Name == name {
				return ghTreeEntry{Exists: true, Mode: e.Mode, Type: e.Type, SHA: e.ID}, nil
			}
		}
		if hdr.Get("X-Next-Page") == "" {
			break
		}
	}
	return ghTreeEntry{}, nil
}

// rawFile is one file at a ref, whole: found is false for a 404.
func (c *glClient) rawFile(ctx context.Context, pp, filePath, ref string) (string, bool, error) {
	var r struct {
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	if err := c.get(ctx, pp+"/repository/files/"+url.PathEscape(filePath), url.Values{"ref": {ref}}, &r); err != nil {
		var ge *ghError
		if errors.As(err, &ge) && ge.Status == http.StatusNotFound {
			return "", false, nil
		}
		return "", false, err
	}
	if r.Encoding != "base64" {
		return r.Content, true, nil
	}
	raw, err := base64.StdEncoding.DecodeString(r.Content)
	if err != nil {
		return "", false, err
	}
	return string(raw), true, nil
}

// ---------------------------------------------------------------- the CI guard (§4.5)

// ciFiles is the resolved CI file set at sha: kind gitlab-ci, the files and
// their contents, and the reasons the resolution refused (a non-empty list
// refuses the write, as an unreadable workflow does on GitHub).
func (w *glWriter) ciFiles(ctx context.Context, owner, repo, sha string) (string, map[string]string, []string, error) {
	files, refusals, err := w.c.glCIFileSet(ctx, owner, repo, sha)
	return ciFileKindGitLab, files, refusals, err
}

// glCISetEntry is one cached resolution, for the QA classification.
type glCISetEntry struct {
	set map[string]bool
	at  time.Time
}

// ciFileSetCached is the CI file set at the default branch's head, cached for
// glCICacheTTL; nil when it cannot be read (the static globs still apply).
func (c *glClient) ciFileSetCached(ctx context.Context, entry string) map[string]bool {
	key := strings.ToLower(entry)
	c.ciMu.Lock()
	e, ok := c.ciCache[key]
	c.ciMu.Unlock()
	if ok && time.Since(e.at) < glCICacheTTL {
		return e.set
	}
	owner, repo, okr := ghOwnerRepo(entry)
	if !okr {
		return nil
	}
	head, err := c.defaultHead(ctx, owner, repo, "")
	if err != nil {
		return nil
	}
	files, _, err := c.glCIFileSet(ctx, owner, repo, head)
	if err != nil {
		return nil
	}
	set := make(map[string]bool, len(files))
	for p := range files {
		set[p] = true
	}
	c.ciMu.Lock()
	c.ciCache[key] = glCISetEntry{set: set, at: time.Now()}
	c.ciMu.Unlock()
	return set
}

// glCIFileSet resolves the project's CI configuration at ref: the file named by
// ci_config_path (default .gitlab-ci.yml) and every local include, string or
// map form, and every child-pipeline local include, followed to glCIMaxFiles.
// Each include it cannot follow statically is a refusal: another project or a
// URL as the CI path, a wildcard, a "$" path, a project, remote, template,
// component or artifact include, a flow mapping, an unreadable file, or more
// than glCIMaxFiles files.
func (c *glClient) glCIFileSet(ctx context.Context, owner, repo, ref string) (map[string]string, []string, error) {
	pp, err := c.projectPath(ctx, owner, repo)
	if err != nil {
		return nil, nil, err
	}
	var p struct {
		CIConfigPath string `json:"ci_config_path"`
	}
	if err := c.get(ctx, pp, nil, &p); err != nil {
		return nil, nil, err
	}
	root := strings.TrimSpace(p.CIConfigPath)
	if strings.ContainsAny(root, "@:") {
		return nil, []string{"ci-config-path"}, nil
	}
	if root == "" {
		root = ".gitlab-ci.yml"
	}
	files := map[string]string{}
	var refusals []string
	queue := []string{strings.TrimPrefix(root, "/")}
	for len(queue) > 0 {
		f := queue[0]
		queue = queue[1:]
		if _, seen := files[f]; seen {
			continue
		}
		if len(files) >= glCIMaxFiles {
			refusals = append(refusals, "ci-too-many-files")
			break
		}
		body, found, err := c.rawFile(ctx, pp, f, ref)
		if err != nil {
			return nil, nil, err
		}
		if !found {
			if f == strings.TrimPrefix(root, "/") && len(files) == 0 {
				return files, refusals, nil // no CI configuration at all
			}
			refusals = append(refusals, "ci-unreadable")
			continue
		}
		files[f] = body
		locals, refused := glCIIncludes(body)
		refusals = append(refusals, refused...)
		queue = append(queue, locals...)
	}
	sort.Strings(refusals)
	return files, glUniq(refusals), nil
}

func glUniq(in []string) []string {
	var out []string
	for i, s := range in {
		if i == 0 || in[i-1] != s {
			out = append(out, s)
		}
	}
	return out
}

// glCIIncludes reads the include entries of one CI file, line by line (the
// dashboard has no YAML library): the local paths to follow and the reasons
// to refuse. It reads every `include:` key at any depth, so a child pipeline's
// `trigger: include:` is followed like a top-level one.
func glCIIncludes(body string) (locals, refusals []string) {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	local := func(v string) {
		v = glYAMLScalar(v)
		switch {
		case v == "":
		case strings.Contains(v, "://"):
			refusals = append(refusals, "ci-include-remote")
		case strings.Contains(v, "$"):
			refusals = append(refusals, "ci-include-variable")
		case strings.ContainsAny(v, "*?["):
			refusals = append(refusals, "ci-include-wildcard")
		default:
			locals = append(locals, strings.TrimPrefix(v, "/"))
		}
	}
	keyed := func(k, v string) {
		switch k {
		case "local":
			local(v)
		case "project", "remote", "template", "component", "artifact":
			refusals = append(refusals, "ci-include-"+k)
		}
	}
	for i := 0; i < len(lines); i++ {
		l := glStripComment(lines[i])
		t := strings.TrimLeft(l, " ")
		t = strings.TrimPrefix(t, "- ")
		if !strings.HasPrefix(t, "include:") {
			continue
		}
		indent := len(l) - len(strings.TrimLeft(l, " "))
		v := strings.TrimSpace(strings.TrimPrefix(t, "include:"))
		switch {
		case strings.HasPrefix(v, "{"):
			refusals = append(refusals, "ci-include-flow")
			continue
		case strings.HasPrefix(v, "["):
			for _, item := range strings.Split(strings.Trim(v, "[]"), ",") {
				local(item)
			}
			continue
		case v != "":
			local(v)
			continue
		}
		// a block: every following line indented deeper than the key
		for j := i + 1; j < len(lines); j++ {
			bl := glStripComment(lines[j])
			if strings.TrimSpace(bl) == "" {
				continue
			}
			if len(bl)-len(strings.TrimLeft(bl, " ")) <= indent {
				break
			}
			bt := strings.TrimSpace(bl)
			item := strings.HasPrefix(bt, "-")
			bt = strings.TrimSpace(strings.TrimPrefix(bt, "-"))
			k, val, hasColon := strings.Cut(bt, ":")
			switch {
			case strings.HasPrefix(bt, "{"):
				refusals = append(refusals, "ci-include-flow")
			case hasColon && glYAMLKeyRe.MatchString(strings.TrimSpace(k)):
				keyed(strings.TrimSpace(k), val)
			case item:
				local(bt)
			}
			i = j
		}
	}
	return locals, refusals
}

// glYAMLKeyRe is a plain mapping key (a quoted URL item is not one).
var glYAMLKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

func glStripComment(l string) string {
	if i := strings.Index(l, " #"); i >= 0 {
		l = l[:i]
	}
	if strings.HasPrefix(strings.TrimSpace(l), "#") {
		return ""
	}
	return strings.TrimRight(l, " \t")
}

func glYAMLScalar(v string) string {
	v = strings.TrimSpace(v)
	v = strings.Trim(v, `"'`)
	return strings.TrimSpace(v)
}

// glCIChanged is the GitLab form of ciSecretsRisk: the first changed path that
// is one of the resolved CI files, if any.
func glCIChanged(files map[string]string, changed []string) (string, bool) {
	for _, c := range changed {
		if _, ok := files[c]; ok {
			return c, true
		}
		if matchAny(qaCIStaticGlobs, c) {
			return c, true
		}
	}
	return "", false
}

// ---------------------------------------------------------------- commitFiles

// commitFiles writes one commit on a new gaos/ branch through the Commits API
// (D-115, §4.5): step 0's guards, then create, or adopt a branch that is
// already there only when its merge-base diff is exactly ours.
func (w *glWriter) commitFiles(ctx context.Context, owner, repo string, fw FileWrite) (string, bool, error) {
	pp, err := w.c.projectPath(ctx, owner, repo)
	if err != nil {
		return "", false, err
	}
	if err := w.guard(ctx, owner, repo, fw); err != nil {
		return "", false, err
	}
	message := glSafeBody(fw.Message)
	if fw.Kind == writeKindCatalog && fw.Trailer != "" {
		message += "\n\n" + catalogTrailer(fw.Trailer)
	}
	_, exists, err := w.refSHA(ctx, owner, repo, fw.Branch)
	if err != nil {
		return "", false, err
	}
	if exists {
		return w.adopt(ctx, pp, owner, repo, fw)
	}
	actions := make([]map[string]any, 0, len(fw.Files))
	for _, f := range fw.Files {
		_, found, err := w.c.rawFile(ctx, pp, f.Path, fw.ParentSHA)
		if err != nil {
			return "", false, err
		}
		a := map[string]any{"file_path": f.Path}
		switch {
		case f.Delete:
			a["action"] = "delete"
		case found:
			a["action"] = "update"
		default:
			a["action"] = "create"
		}
		if !f.Delete {
			a["content"] = base64.StdEncoding.EncodeToString([]byte(f.Content))
			a["encoding"] = "base64"
			if f.Mode == "100755" {
				a["execute_filemode"] = true
			}
		}
		actions = append(actions, a)
	}
	b, _, err := w.c.do(ctx, http.MethodPost, pp+"/repository/commits", nil, map[string]any{
		"branch": fw.Branch, "start_sha": fw.ParentSHA, "commit_message": message, "actions": actions})
	var ge *ghError
	if errors.As(err, &ge) && ge.Status == http.StatusBadRequest {
		// The branch may have appeared between the read and the write: adopt it.
		if _, now, rerr := w.refSHA(ctx, owner, repo, fw.Branch); rerr == nil && now {
			return w.adopt(ctx, pp, owner, repo, fw)
		}
		return "", false, err
	}
	if err != nil {
		return "", false, err
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(b, &out); err != nil || out.ID == "" {
		return "", false, errors.New("the commit answer names no commit")
	}
	return out.ID, true, nil
}

// guard is §4.5 step 0: the branch namespace, the catalog's repository and
// path, and no write into a CI file or (for a fix) the automation directory.
func (w *glWriter) guard(ctx context.Context, owner, repo string, fw FileWrite) error {
	switch fw.Kind {
	case writeKindFix:
		if !strings.HasPrefix(fw.Branch, fixRefPrefix) {
			return errors.New("a fix write goes to a " + fixRefPrefix + " branch")
		}
	case writeKindCatalog:
		if !strings.HasPrefix(fw.Branch, catalogRefPrefix) {
			return errors.New("a catalog write goes to a " + catalogRefPrefix + " branch")
		}
		if !containsFold(fw.Allowed, owner+"/"+repo) {
			return errors.New("refused: the repository is not one of the product's automation repositories")
		}
	default:
		return errors.New("unknown write kind")
	}
	if !glRefOK(fw.Branch) {
		return &forgeRefusal{Reason: "branch-name"}
	}
	ci, refusals, err := w.c.glCIFileSet(ctx, owner, repo, fw.ParentSHA)
	if err != nil {
		return err
	}
	if len(refusals) > 0 {
		return &forgeRefusal{Reason: "ci-unreadable"}
	}
	catalogPrefix := "docs/test-catalog/"
	if fw.Dir != "" {
		catalogPrefix = fw.Dir + "/" + catalogPrefix
	}
	for _, f := range fw.Files {
		p := f.Path
		if _, isCI := ci[p]; isCI || matchAny(qaCIStaticGlobs, p) {
			return &forgeRefusal{Reason: "ci-file"}
		}
		switch fw.Kind {
		case writeKindCatalog:
			if !strings.HasPrefix(p, catalogPrefix) || strings.Contains(p, "..") {
				return errors.New("refused: a catalog write goes under " + catalogPrefix)
			}
		case writeKindFix:
			if fw.Dir != "" && strings.HasPrefix(p, fw.Dir+"/") {
				return errors.New("refused: a fix never writes into the automation directory")
			}
		}
	}
	return nil
}

// adopt accepts a branch that is already there only when its merge-base diff
// against the parent lists exactly our paths, each with our content (or gone,
// for a delete), and its head commit carries our trailer. The commit author is
// not read: GitLab author fields are free text.
func (w *glWriter) adopt(ctx context.Context, pp, owner, repo string, fw FileWrite) (string, bool, error) {
	notOurs := func() (string, bool, error) {
		if fw.Kind == writeKindFix {
			return "", false, &fixBlock{BlockBranchExists, "the branch is not ours"}
		}
		return "", false, errRefExists
	}
	head, _, err := w.refSHA(ctx, owner, repo, fw.Branch)
	if err != nil {
		return "", false, err
	}
	var cmp struct {
		Diffs []struct {
			OldPath string `json:"old_path"`
			NewPath string `json:"new_path"`
		} `json:"diffs"`
	}
	q := url.Values{"from": {fw.ParentSHA}, "to": {fw.Branch}, "straight": {"false"}}
	if err := w.c.get(ctx, pp+"/repository/compare", q, &cmp); err != nil {
		return "", false, err
	}
	want := map[string]bool{}
	for _, f := range fw.Files {
		want[f.Path] = true
	}
	got := map[string]bool{}
	for _, d := range cmp.Diffs {
		got[d.OldPath] = true
		got[d.NewPath] = true
	}
	if len(got) != len(want) {
		return notOurs()
	}
	for p := range got {
		if !want[p] {
			return notOurs()
		}
	}
	for _, f := range fw.Files {
		body, found, err := w.c.rawFile(ctx, pp, f.Path, head)
		if err != nil {
			return "", false, err
		}
		if f.Delete == found || (!f.Delete && body != f.Content) {
			return notOurs()
		}
	}
	var cm struct {
		Message string `json:"message"`
	}
	if err := w.c.get(ctx, pp+"/repository/commits/"+url.PathEscape(head), nil, &cm); err != nil {
		return "", false, err
	}
	switch fw.Kind {
	case writeKindFix:
		if !hasTrailer(cm.Message, fw.Trailer) {
			return notOurs()
		}
	case writeKindCatalog:
		if fw.Trailer == "" || !strings.Contains(cm.Message, catalogTrailer(fw.Trailer)) {
			return notOurs()
		}
	}
	return head, false, nil
}

// ---------------------------------------------------------------- merge requests

func (w *glWriter) findPR(ctx context.Context, owner, repo, branch string) (int, string, bool, error) {
	pp, err := w.c.projectPath(ctx, owner, repo)
	if err != nil {
		return 0, "", false, err
	}
	var mrs []struct {
		IID    int    `json:"iid"`
		WebURL string `json:"web_url"`
	}
	q := url.Values{"source_branch": {branch}, "state": {"opened"}}
	if err := w.c.get(ctx, pp+"/merge_requests", q, &mrs); err != nil {
		return 0, "", false, err
	}
	if len(mrs) == 0 {
		return 0, "", false, nil
	}
	return mrs[0].IID, mrs[0].WebURL, true, nil
}

// createPR opens a draft merge request that removes its source branch on merge.
func (w *glWriter) createPR(ctx context.Context, owner, repo, title, head, base, body string) (int, string, error) {
	pp, err := w.c.projectPath(ctx, owner, repo)
	if err != nil {
		return 0, "", err
	}
	t := glSafeBody(strings.TrimPrefix(title, "Draft: "))
	b, _, err := w.c.do(ctx, http.MethodPost, pp+"/merge_requests", nil, map[string]any{
		"source_branch": head, "target_branch": base, "title": "Draft: " + t,
		"description": glSafeBody(body), "remove_source_branch": true})
	if err != nil {
		return 0, "", err
	}
	var mr struct {
		IID    int    `json:"iid"`
		WebURL string `json:"web_url"`
	}
	if err := json.Unmarshal(b, &mr); err != nil || mr.IID == 0 {
		return 0, "", errors.New("the merge-request answer names no merge request")
	}
	return mr.IID, mr.WebURL, nil
}

func (w *glWriter) addLabels(ctx context.Context, owner, repo string, n int, labels []string) error {
	pp, err := w.c.projectPath(ctx, owner, repo)
	if err != nil {
		return err
	}
	_, _, err = w.c.do(ctx, http.MethodPut, pp+"/merge_requests/"+strconv.Itoa(n), nil,
		map[string]any{"add_labels": strings.Join(labels, ",")})
	return err
}

func (w *glWriter) addComment(ctx context.Context, owner, repo string, n int, body string) error {
	pp, err := w.c.projectPath(ctx, owner, repo)
	if err != nil {
		return err
	}
	_, _, err = w.c.do(ctx, http.MethodPost, pp+"/merge_requests/"+strconv.Itoa(n)+"/notes", nil,
		map[string]any{"body": glSafeBody(body)})
	return err
}

func (w *glWriter) closePR(ctx context.Context, owner, repo string, n int) error {
	pp, err := w.c.projectPath(ctx, owner, repo)
	if err != nil {
		return err
	}
	_, _, err = w.c.do(ctx, http.MethodPut, pp+"/merge_requests/"+strconv.Itoa(n), nil,
		map[string]any{"state_event": "close"})
	return err
}

func (w *glWriter) prState(ctx context.Context, owner, repo string, n int) (string, error) {
	mr, _, err := w.c.mergeRequest(ctx, owner, repo, n)
	if err != nil {
		return "", err
	}
	switch mr.State {
	case "merged":
		return FixPRMerged, nil
	case "closed", "locked":
		return FixPRClosed, nil
	}
	return "open", nil
}

// deleteRef deletes a gaos/fix- branch, and nothing else, as on GitHub.
func (w *glWriter) deleteRef(ctx context.Context, owner, repo, branch string) error {
	if !strings.HasPrefix(branch, fixRefPrefix) || strings.Contains(branch, "..") || !glRefOK(branch) {
		return errors.New("only a " + fixRefPrefix + " branch is deleted")
	}
	pp, err := w.c.projectPath(ctx, owner, repo)
	if err != nil {
		return err
	}
	_, _, err = w.c.do(ctx, http.MethodDelete, pp+"/repository/branches/"+url.PathEscape(branch), nil, nil)
	return err
}
