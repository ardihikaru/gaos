package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The GitHub side of a repository card's pull request (D-155, BR-81). It uses the issue token, on a
// writer of its own: the methods below are all it can do. It creates branches that start with
// gaos/issue- and never moves, deletes or closes anything.

const (
	issueRefPrefix = "gaos/issue-"
	modeSubmodule  = "160000"
	modeSymlinkGit = "120000"
	ghTreeMaxBody  = 16 << 20
)

type issuePRWriter struct{ w *ghWriter }

// ghTreeNode is one file of a commit, as GitHub's recursive tree gives it.
type ghTreeNode struct {
	Mode, Type, SHA string
	Size            int64
}

// ghFail turns an error of the client into the reason the operator reads. GitHub's text is not kept.
func ghFail(err error) error {
	var own *repoPRError
	if errors.As(err, &own) {
		return own
	}
	var ge *ghError
	if !errors.As(err, &ge) {
		return &repoPRError{Code: "no-answer"}
	}
	switch {
	case ge.Limited || ge.Status == 429:
		return &repoPRError{Code: "rate-limited"}
	case ge.Status == 401:
		return &repoPRError{Code: "token-invalid"}
	case ge.Status == 403, ge.Status == 404:
		return &repoPRError{Code: "token-refused"}
	case ge.Status >= 500:
		return &repoPRError{Code: "no-answer"}
	}
	return &repoPRError{Code: "github-error"}
}

func splitRepo(repo string) (owner, name string) {
	owner, name, _ = strings.Cut(repo, "/")
	return owner, name
}

func (p *issuePRWriter) url(repo string) string { return p.w.repoURL(splitRepo(repo)) }

// tree reads every file of a commit or tree. An incomplete list is an error, never a short list.
func (p *issuePRWriter) tree(ctx context.Context, repo, sha string) (map[string]ghTreeNode, error) {
	raw, err := p.w.c.doUpTo(ctx, http.MethodGet, p.url(repo)+"/git/trees/"+url.PathEscape(sha)+"?recursive=1", nil, ghTreeMaxBody+1)
	if err != nil {
		return nil, ghFail(err)
	}
	var r struct {
		Truncated bool `json:"truncated"`
		Tree      []struct {
			Path string `json:"path"`
			Mode string `json:"mode"`
			Type string `json:"type"`
			SHA  string `json:"sha"`
			Size int64  `json:"size"`
		} `json:"tree"`
	}
	if len(raw) > ghTreeMaxBody {
		return nil, errTreeTooLarge
	}
	if json.Unmarshal(raw, &r) != nil || r.Tree == nil {
		return nil, &repoPRError{Code: "no-answer"}
	}
	out := make(map[string]ghTreeNode, len(r.Tree))
	for _, e := range r.Tree {
		if e.Type != "tree" {
			out[e.Path] = ghTreeNode{e.Mode, e.Type, e.SHA, e.Size}
		}
	}
	if r.Truncated || len(out) > treeMaxEntries {
		return nil, errTreeTooLarge
	}
	return out, nil
}

func (p *issuePRWriter) blob(ctx context.Context, repo, sha string) ([]byte, error) {
	var r struct {
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	if err := p.w.c.get(ctx, p.url(repo)+"/git/blobs/"+url.PathEscape(sha), &r); err != nil {
		return nil, ghFail(err)
	}
	b, err := base64.StdEncoding.DecodeString(strings.NewReplacer("\n", "", "\r", "").Replace(r.Content))
	if err != nil || r.Encoding != "base64" || gitBlobSHA(b) != sha {
		return nil, &repoPRError{Code: "no-answer"}
	}
	return b, nil
}

// issueRepoFacts is what GAOS needs to know of a repository before it writes to it.
type issueRepoFacts struct {
	Default string `json:"default_branch"`
	Private bool   `json:"private"`
	NodeID  string `json:"node_id"`
}

func (p *issuePRWriter) facts(ctx context.Context, repo string) (issueRepoFacts, error) {
	var r issueRepoFacts
	if err := p.w.c.get(ctx, p.url(repo), &r); err != nil {
		return r, ghFail(err)
	}
	if r.Default == "" {
		return r, &repoPRError{Code: "no-answer"}
	}
	return r, nil
}

// mayPublish refuses a repository that is not private, or that has a CI file at the pinned commit
// (pinned, nil when that was checked before), or at the head of the source or the default branch.
// Only a complete list says "no CI"; anything that cannot be read is an error.
func (p *issuePRWriter) mayPublish(ctx context.Context, repo, branch string, pinned map[string]ghTreeNode) (def, refused string, err error) {
	facts, err := p.facts(ctx, repo)
	if err != nil {
		return "", "", err
	}
	if !facts.Private {
		return facts.Default, "This repository is not private. What is published there cannot be taken back.", nil
	}
	lists := []map[string]ghTreeNode{pinned}
	var last string
	for i, b := range []string{branch, facts.Default} {
		if i == 1 && b == branch {
			break
		}
		owner, name := splitRepo(repo)
		sha, found, err := p.w.refSHA(ctx, owner, name, b)
		if err != nil {
			return "", "", ghFail(err)
		}
		if !found {
			return "", "The branch " + b + " is not on GitHub any more.", nil
		}
		if sha == last {
			continue
		}
		last = sha
		t, err := p.tree(ctx, repo, sha)
		if err != nil {
			return "", "", err
		}
		lists = append(lists, t)
	}
	for _, t := range lists {
		var first string
		for file := range t {
			if isCIFile(file) && (first == "" || file < first) {
				first = file
			}
		}
		if first != "" {
			return facts.Default, "This repository has CI (" + first + "), which could run this code before anyone has read it.", nil
		}
	}
	return facts.Default, "", nil
}

// ---------------------------------------------------------------- the writes

// makeCommit stores the change as one commit on the pinned one. No branch shows it yet. The tree
// GitHub made is read back and must be the pinned one plus the change, or nothing goes further.
func (p *issuePRWriter) makeCommit(ctx context.Context, repo, message string, c repositoryChange) (string, error) {
	owner, name := splitRepo(repo)
	parent, err := p.w.commit(ctx, owner, name, c.Commit)
	if err != nil {
		return "", ghFail(err)
	}
	want := make(map[string]string, len(c.base)+len(c.Files))
	for file, n := range c.base {
		want[file] = n.Mode + n.SHA
	}
	items := make([]map[string]any, 0, len(c.Files))
	for _, f := range c.Files {
		item := map[string]any{"path": f.Path, "mode": f.Mode, "type": "blob"}
		if f.Kind == changeDeleted {
			item["mode"], item["type"], item["sha"] = c.base[f.Path].Mode, c.base[f.Path].Type, nil
			delete(want, f.Path)
		} else {
			item["content"] = f.Text
			want[f.Path] = f.Mode + f.SHA
		}
		items = append(items, item)
	}
	var made struct {
		SHA string `json:"sha"`
	}
	if err := p.w.post(ctx, p.url(repo)+"/git/trees", map[string]any{"base_tree": parent.Tree, "tree": items}, &made); err != nil {
		return "", ghFail(err)
	}
	got, err := p.tree(ctx, repo, made.SHA)
	if err != nil {
		return "", err
	}
	same := len(got) == len(want)
	for file, n := range got {
		same = same && want[file] == n.Mode+n.SHA
	}
	if !same {
		return "", &repoPRError{Code: "tree-differs"}
	}
	sha, err := p.w.createCommit(ctx, owner, name, message, made.SHA, c.Commit)
	if err != nil {
		return "", ghFail(err)
	}
	if !repositoryCommit.MatchString(sha) {
		return "", &repoPRError{Code: "no-answer"}
	}
	return sha, nil
}

// branchPlan is a branch GAOS may create.
type branchPlan struct {
	Repo, Name, Commit, Source string
	Issue                      int
}

// makeBranch creates the branch at our commit, from the issue when GitHub allows that. link says
// whether it is linked to the issue: linked, refused or unknown. An existing branch is ours only when
// it is at our commit; another one is left alone.
func (p *issuePRWriter) makeBranch(ctx context.Context, b branchPlan) (link string, err error) {
	facts, err := p.facts(ctx, b.Repo)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(b.Name, issueRefPrefix) || !validRepositoryBranch(b.Name) || b.Name == b.Source || b.Name == facts.Default {
		return "", &repoPRError{Code: "branch-taken"}
	}
	if there, err := p.branchAt(ctx, b); err != nil || there {
		return "unknown", err
	}
	owner, name := splitRepo(b.Repo)
	var issue struct {
		NodeID string `json:"node_id"`
	}
	if err := p.w.c.get(ctx, fmt.Sprintf("%s/issues/%d", p.url(b.Repo), b.Issue), &issue); err != nil {
		return "", ghFail(err)
	}
	var r struct {
		Data struct {
			Made struct {
				Linked *struct {
					ID string `json:"id"`
				} `json:"linkedBranch"`
			} `json:"createLinkedBranch"`
		} `json:"data"`
	}
	const q = `mutation($issue:ID!,$oid:GitObjectID!,$name:String!,$repo:ID!){createLinkedBranch(input:{issueId:$issue,oid:$oid,name:$name,repositoryId:$repo}){linkedBranch{id}}}`
	err = p.w.post(ctx, p.w.c.base+"/graphql", map[string]any{"query": q, "variables": map[string]any{
		"issue": issue.NodeID, "oid": b.Commit, "name": b.Name, "repo": facts.NodeID}}, &r)
	var ge *ghError
	switch {
	case err == nil && r.Data.Made.Linked != nil:
		if there, err := p.branchSoon(ctx, b); err != nil || there {
			return "linked", err
		}
		return "", &repoPRError{Code: "no-answer"}
	case err != nil && (!errors.As(err, &ge) || ge.Status >= 500):
		if there, err := p.branchSoon(ctx, b); err != nil || there {
			return "unknown", err
		}
		return "", &repoPRError{Code: "no-answer"}
	case err != nil && (ge.Limited || ge.Status == 401):
		return "", ghFail(err)
	}
	// GitHub refused the link. The branch without it still carries the work.
	err = p.w.post(ctx, p.url(b.Repo)+"/git/refs", map[string]string{"ref": "refs/heads/" + b.Name, "sha": b.Commit}, nil)
	if errors.As(err, &ge) && ge.Status == 422 {
		sha, found, rerr := p.w.refSHA(ctx, owner, name, b.Name)
		switch {
		case rerr != nil:
			return "", ghFail(rerr)
		case found && sha == b.Commit:
			return "unknown", nil
		case found:
			return "", &repoPRError{Code: "branch-taken"}
		}
	}
	if err != nil {
		return "", ghFail(err)
	}
	return "refused", nil
}

// branchAt reads the branch: true at our commit, false when there is none, branch-taken otherwise.
func (p *issuePRWriter) branchAt(ctx context.Context, b branchPlan) (bool, error) {
	owner, name := splitRepo(b.Repo)
	sha, found, err := p.w.refSHA(ctx, owner, name, b.Name)
	switch {
	case err != nil:
		return false, ghFail(err)
	case found && sha != b.Commit:
		return false, &repoPRError{Code: "branch-taken"}
	}
	return found, nil
}

// pullFacts reads one pull request.
func (p *issuePRWriter) pullFacts(ctx context.Context, repo string, n int) (pullFacts, error) {
	owner, name := splitRepo(repo)
	pr, err := p.w.c.pullRequest(ctx, owner, name, n)
	if err != nil {
		return pullFacts{}, ghFail(err)
	}
	f := pullFacts{PR: pr, State: "open"}
	switch {
	case pr.Merged:
		f.State = FixPRMerged
	case pr.State == "closed":
		f.State = FixPRClosed
	}
	return f, nil
}

// addLabel marks the pull request as an AI's.
func (p *issuePRWriter) addLabel(ctx context.Context, repo string, n int) error {
	owner, name := splitRepo(repo)
	if err := p.w.addLabels(ctx, owner, name, n, []string{LabelAIAssisted}); err != nil {
		return ghFail(err)
	}
	return nil
}

// mergePull merges a branch GAOS made, only while its head is the given commit: GitHub refuses any other.
// It is the one merge that the issue token is used for (BR-82).
func (p *issuePRWriter) mergePull(ctx context.Context, repo string, n int, branch, head string) error {
	if !strings.HasPrefix(branch, issueRefPrefix) || !repositoryCommit.MatchString(head) || n < 1 {
		return &repoPRError{Code: "merge-refused", Text: "GAOS merges only a commit it made."}
	}
	body, err := json.Marshal(map[string]string{"merge_method": "merge", "sha": head})
	if err != nil {
		return err
	}
	_, err = p.w.c.do(ctx, http.MethodPut, fmt.Sprintf("%s/pulls/%d/merge", p.url(repo), n), body)
	var ge *ghError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ge) && ge.Status == 405:
		return &repoPRError{Code: "merge-refused", Text: "GitHub refused the merge: a conflict, or this repository does not allow merge commits."}
	case errors.As(err, &ge) && ge.Status == 409:
		return &repoPRError{Code: "merge-refused", Text: whySentence(whyCommits, "", "")}
	}
	return ghFail(err)
}

// issuePRBranchWait is the pause between two looks at a branch that should exist.
var issuePRBranchWait = time.Second

func (p *issuePRWriter) branchSoon(ctx context.Context, b branchPlan) (bool, error) {
	for i := 0; ; i++ {
		there, err := p.branchAt(ctx, b)
		if there || err != nil || i == 2 {
			return there, err
		}
		select {
		case <-ctx.Done():
			return false, &repoPRError{Code: "no-answer"}
		case <-time.After(issuePRBranchWait):
		}
	}
}

// pullFrom finds the newest pull request that our account opened from a branch of this repository.
func (p *issuePRWriter) pullFrom(ctx context.Context, repo, branch, author string) (ghPR, bool, error) {
	owner, _ := splitRepo(repo)
	q := url.Values{"head": {owner + ":" + branch}, "state": {"all"}}
	var prs []ghPR
	if err := p.w.c.get(ctx, p.url(repo)+"/pulls?"+q.Encode(), &prs); err != nil {
		return ghPR{}, false, ghFail(err)
	}
	var best ghPR
	for _, pr := range prs {
		if pr.Head.Ref == branch && strings.EqualFold(pr.User.Login, author) && (best.Number == 0 || pr.State == "open" || (best.State != "open" && pr.Number > best.Number)) {
			best = pr
		}
	}
	return best, best.Number > 0, nil
}

func (p *issuePRWriter) openPull(ctx context.Context, repo, title, head, base, body string) (int, error) {
	if !strings.HasPrefix(head, issueRefPrefix) {
		return 0, &repoPRError{Code: "branch-taken"}
	}
	var r struct {
		Number int `json:"number"`
	}
	if err := p.w.post(ctx, p.url(repo)+"/pulls", map[string]any{"title": title, "head": head, "base": base, "body": body, "draft": false}, &r); err != nil {
		return 0, ghFail(err)
	}
	if r.Number < 1 {
		return 0, &repoPRError{Code: "no-answer"}
	}
	return r.Number, nil
}

// askReview asks login for a review. GitHub's answer lists who was asked; only that counts.
func (p *issuePRWriter) askReview(ctx context.Context, repo string, number int, login string) error {
	var r struct {
		Asked []struct {
			Login string `json:"login"`
		} `json:"requested_reviewers"`
	}
	err := p.w.post(ctx, fmt.Sprintf("%s/pulls/%d/requested_reviewers", p.url(repo), number), map[string]any{"reviewers": []string{login}}, &r)
	var ge *ghError
	if errors.As(err, &ge) && ge.Status == 422 {
		return &repoPRError{Code: "reviewer-refused"}
	}
	if err != nil {
		return ghFail(err)
	}
	for _, a := range r.Asked {
		if strings.EqualFold(a.Login, login) {
			return nil
		}
	}
	return &repoPRError{Code: "reviewer-refused"}
}
