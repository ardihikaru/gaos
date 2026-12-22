package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// The review token's reads and the pinned post of the revision loop (D-112,
// docs/designs/pr-revision-loop.md §4.3, §4.6). The list reads take one page of
// 100: a full page is read as possibly truncated, and the caller refuses it.

// ghListMax is the page size of the review and comment lists.
const ghListMax = 100

// ghReviewRead is one submitted review, as the list reads it. The POST body is
// ghReview; this is the other direction.
type ghReviewRead struct {
	ID       int64  `json:"id"`
	State    string `json:"state"`
	Body     string `json:"body"`
	CommitID string `json:"commit_id"`
	User     struct {
		Login string `json:"login"`
	} `json:"user"`
}

// ghReviewComment is one inline comment of a review.
type ghReviewComment struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Body string `json:"body"`
}

// ghIssueComment is one conversation comment of a pull request.
type ghIssueComment struct {
	ID   int64  `json:"id"`
	Body string `json:"body"`
	User struct {
		Login string `json:"login"`
	} `json:"user"`
}

// pullReviews lists a pull request's reviews (one page of 100).
func (c *ghClient) pullReviews(ctx context.Context, owner, repo string, number int) ([]ghReviewRead, error) {
	var out []ghReviewRead
	u := fmt.Sprintf("%s/repos/%s/%s/pulls/%d/reviews?per_page=%d", c.base, url.PathEscape(owner), url.PathEscape(repo), number, ghListMax)
	if err := c.get(ctx, u, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// reviewComments lists one review's inline comments (one page of 100).
func (c *ghClient) reviewComments(ctx context.Context, owner, repo string, number int, id int64) ([]ghReviewComment, error) {
	var out []ghReviewComment
	u := fmt.Sprintf("%s/repos/%s/%s/pulls/%d/reviews/%d/comments?per_page=%d", c.base, url.PathEscape(owner), url.PathEscape(repo), number, id, ghListMax)
	if err := c.get(ctx, u, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// collaboratorPermission is a login's permission on a repository: admin,
// maintain, write, triage, read or none. Association is not permission (D-112).
func (c *ghClient) collaboratorPermission(ctx context.Context, owner, repo, login string) (string, error) {
	var out struct {
		Permission string `json:"permission"`
	}
	u := fmt.Sprintf("%s/repos/%s/%s/collaborators/%s/permission", c.base, url.PathEscape(owner), url.PathEscape(repo), url.PathEscape(login))
	if err := c.get(ctx, u, &out); err != nil {
		return "", err
	}
	return strings.ToLower(out.Permission), nil
}

// issueComments lists the newest page of a pull request's conversation comments.
func (c *ghClient) issueComments(ctx context.Context, owner, repo string, number int) ([]ghIssueComment, error) {
	var out []ghIssueComment
	u := fmt.Sprintf("%s/repos/%s/%s/issues/%d/comments?per_page=%d&sort=created&direction=desc", c.base, url.PathEscape(owner), url.PathEscape(repo), number, ghListMax)
	if err := c.get(ctx, u, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// postReviewAt posts a review pinned to the commit the reviewer read (§4.6).
// GitHub answers 422 when that commit is no longer on the pull request.
func (c *ghClient) postReviewAt(ctx context.Context, owner, repo string, number int, body, event, commitID string) error {
	if event != ghEventComment && event != ghEventRequestChanges {
		return fmt.Errorf("refused review event %q", event)
	}
	if commitID == "" {
		return c.postReview(ctx, owner, repo, number, body, event)
	}
	return c.postReviewInline(ctx, owner, repo, number, body, event, commitID, nil)
}

// postReviewInline is postReviewAt with comments on lines of the new version of the files (D-148). It
// is one request, so GitHub takes the whole review or none of it: a comment on a line it does not
// accept is a 422, as a commit that is gone is.
func (c *ghClient) postReviewInline(ctx context.Context, owner, repo string, number int, body, event, commitID string, comments []inlineComment) error {
	if event != ghEventComment && event != ghEventRequestChanges {
		return fmt.Errorf("refused review event %q", event)
	}
	type lineComment struct {
		Path string `json:"path"`
		Line int    `json:"line"`
		Side string `json:"side"`
		Body string `json:"body"`
	}
	var cs []lineComment
	for _, cm := range comments {
		cs = append(cs, lineComment{Path: cm.Path, Line: cm.Line, Side: "RIGHT", Body: cm.Body})
	}
	u := fmt.Sprintf("%s/repos/%s/%s/pulls/%d/reviews", c.base, url.PathEscape(owner), url.PathEscape(repo), number)
	b, err := json.Marshal(struct {
		ghReview
		CommitID string        `json:"commit_id"`
		Comments []lineComment `json:"comments,omitempty"`
	}{ghReview{Body: body, Event: event}, commitID, cs})
	if err != nil {
		return err
	}
	_, err = c.do(ctx, http.MethodPost, u, b)
	return err
}

// writePermission reports whether a permission may steer a push (§4.3).
func writePermission(p string) bool {
	switch strings.ToLower(p) {
	case "write", "maintain", "admin":
		return true
	}
	return false
}

// ghRepoFacts is what the link check reads of a repository (D-127). Permissions describe the
// token's ACCOUNT on the repository; absent means the answer is not a repository the token sees.
type ghRepoFacts struct {
	FullName    string `json:"full_name"`
	Private     bool   `json:"private"`
	Permissions *struct {
		Push bool `json:"push"`
	} `json:"permissions"`
}

// repoFacts reads GET /repos/{owner}/{repo}, each part escaped.
func (c *ghClient) repoFacts(ctx context.Context, owner, repo string) (ghRepoFacts, error) {
	var out ghRepoFacts
	u := c.base + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo)
	if err := c.get(ctx, u, &out); err != nil {
		return ghRepoFacts{}, err
	}
	return out, nil
}
