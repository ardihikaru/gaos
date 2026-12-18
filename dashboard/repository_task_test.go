package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepositoryTaskTargetsAndIssueReceipts(t *testing.T) {
	token := filepath.Join(t.TempDir(), "issue-token")
	if err := os.WriteFile(token, []byte(ghTokenFineGrained+strings.Repeat("x", 40)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GAOS_GITHUB_ISSUE_TOKEN_FILE", token)
	t.Setenv("GAOS_GITHUB_ISSUE_REPOS", "example/first")
	if repositoryIssuesFromEnv(&ghClient{}, "", "") == nil {
		t.Fatal("the configured issue writer did not initialize")
	}

	in := repositoryTaskInput{Title: " Add focused unit tests ", Targets: []repositoryTaskTarget{
		{Repository: "Example/Second", Branch: "develop"},
		{Repository: "example/first", Branch: "feature/unit"},
	}}
	normalized, digest, err := normalizeRepositoryTask(in)
	if err != nil || normalized.Title != "Add focused unit tests" || len(digest) != 64 ||
		normalized.Targets[0] != (repositoryTaskTarget{Repository: "example/first", Branch: "feature/unit"}) {
		t.Fatalf("the normalized batch lost its explicit branch mapping: %v, %v", normalized, err)
	}
	in.Targets[1].Branch = ""
	if _, _, err := normalizeRepositoryTask(in); err == nil {
		t.Fatal("the validator accepted a selected repository without a branch")
	}
	in.Targets[1] = repositoryTaskTarget{"example/second", "develop"}
	if _, _, err := normalizeRepositoryTask(in); err == nil {
		t.Fatal("the validator accepted the same repository twice")
	}

	e := repositoryTaskEntry{repositoryTaskTarget: normalized.Targets[0], Card: "task-test",
		Commit: strings.Repeat("a", 40), State: "claimed", Attempt: "receipt-nonce", Writer: "writer"}
	b := repositoryTaskBatch{Title: normalized.Title, Description: "Cover a pure helper."}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /repos/example/first/issues", func(w http.ResponseWriter, r *http.Request) {
		var issue struct{ Title, Body string }
		if json.NewDecoder(r.Body).Decode(&issue) != nil || issue.Title != b.Title ||
			!strings.Contains(issue.Body, repositoryIssueMarker(e)) || !strings.Contains(issue.Body, e.Commit) {
			t.Error("the issue request did not carry the pinned source and receipt marker")
		}
		writeBoardJSON(w, http.StatusCreated, map[string]int{"number": 8})
	})
	mux.HandleFunc("GET /repos/example/first/issues/8", func(w http.ResponseWriter, r *http.Request) {
		writeBoardJSON(w, http.StatusOK, map[string]any{
			"number": 8, "body": repositoryIssueMarker(e), "user": map[string]string{"login": "writer"},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := &repositoryIssueWriter{github: newGHClient(ghConfig{base: srv.URL, token: "fake-token"})}
	state, issue := client.createIssue(context.Background(), b, e)
	if state != "published" || issue != 8 || client.reconcileIssue(context.Background(), e, issue) != nil {
		t.Fatalf("the issue receipt did not verify: state=%q issue=%d", state, issue)
	}
	e.Writer = "different-writer"
	if err := client.reconcileIssue(context.Background(), e, issue); err == nil {
		t.Fatal("the receipt linked an issue by a different writer")
	}
}
