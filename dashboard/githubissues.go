package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type repositoryIssueWriter struct {
	github  *ghClient
	reader  *ghClient
	allowed map[string]bool
	mu      sync.Mutex
}

func repositoryIssuesFromEnv(reader *ghClient, review, autoFix string) *repositoryIssueWriter {
	cfg := ghConfigFromVar("GAOS_GITHUB_ISSUE_TOKEN_FILE")
	if reader == nil || !strings.HasPrefix(cfg.token, ghTokenFineGrained) ||
		cfg.token == review || cfg.token == autoFix {
		return nil
	}
	allowed := make(map[string]bool)
	for _, repo := range strings.FieldsFunc(os.Getenv("GAOS_GITHUB_ISSUE_REPOS"), func(r rune) bool { return r == ',' || r == ' ' }) {
		ref, ok := parseRepo(repo)
		if !ok || ref.Forge != forgeGitHub {
			return nil
		}
		allowed[strings.ToLower(repo)] = true
	}
	if len(allowed) == 0 {
		return nil
	}
	cfg.platform = "github-issues"
	return &repositoryIssueWriter{github: newGHClient(cfg), reader: reader, allowed: allowed}
}

func repositoryGitHubPath(repo string) string {
	owner, name, _ := strings.Cut(repo, "/")
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name)
}

func (g *repositoryIssueWriter) branchCommit(ctx context.Context, repo, branch string) (string, error) {
	var out struct {
		Name   string
		Commit struct{ SHA string }
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	u := g.reader.base + repositoryGitHubPath(repo) + "/branches/" + url.PathEscape(branch)
	if err := g.reader.get(ctx, u, &out); err != nil || out.Name != branch || !repositoryCommit.MatchString(out.Commit.SHA) {
		return "", reject("Could not verify source branch " + branch + " on " + repo + ".")
	}
	return out.Commit.SHA, nil
}

func repositoryIssueMarker(e repositoryTaskEntry) string {
	return "<!-- gaos-task:" + e.Card + ":" + e.Attempt + " -->"
}

func (g *repositoryIssueWriter) createIssue(ctx context.Context, batch repositoryTaskBatch, e repositoryTaskEntry) (string, int) {
	description := strings.TrimSpace(batch.Description + "\n\nSource branch: `" + e.Branch + "` (" + e.Commit + ")\n\n" + repositoryIssueMarker(e))
	raw, _ := json.Marshal(map[string]string{"title": batch.Title, "body": description})
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, g.github.base+repositoryGitHubPath(e.Repository)+"/issues", bytes.NewReader(raw))
	if err != nil {
		return "rejected", 0
	}
	request.Header.Set("Authorization", "Bearer "+g.github.token)
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	reply, err := g.github.hc.Do(request)
	if err != nil {
		return "uncertain", 0
	}
	defer reply.Body.Close()
	switch reply.StatusCode {
	case http.StatusCreated:
		var out struct{ Number int }
		if json.NewDecoder(io.LimitReader(reply.Body, ghMaxBody)).Decode(&out) == nil && out.Number > 0 {
			return "published", out.Number
		}
	case 400, 401, 403, 404, 410, 422, 429:
		return "rejected", 0
	}
	return "uncertain", 0
}

func (g *repositoryIssueWriter) reconcileIssue(ctx context.Context, entry repositoryTaskEntry, number int) error {
	var issue struct {
		Number      int
		Body        string
		PullRequest json.RawMessage `json:"pull_request"`
		User        struct{ Login string }
	}
	u := fmt.Sprintf("%s%s/issues/%d", g.github.base, repositoryGitHubPath(entry.Repository), number)
	if err := g.github.get(ctx, u, &issue); err != nil || issue.Number != number || len(issue.PullRequest) != 0 ||
		!strings.EqualFold(issue.User.Login, entry.Writer) {
		return reject("The issue could not be verified for this repository task.")
	}
	for _, line := range strings.Split(issue.Body, "\n") {
		if strings.TrimSpace(line) == repositoryIssueMarker(entry) {
			return nil
		}
	}
	return reject("The issue does not contain the matching GAOS receipt marker.")
}
