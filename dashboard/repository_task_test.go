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
	for _, p := range []string{"claude", "claude-ardi", "claude-personal", "claude-lucky"} {
		t.Setenv("GAOS_REPOSITORY_TASK_PROVIDER", p)
		if repositoryProvider() != p {
			t.Fatalf("the repository task provider %q was not accepted", p)
		}
	}
	t.Setenv("GAOS_REPOSITORY_TASK_PROVIDER", "antigravity")
	if repositoryProvider() != "" {
		t.Fatal("the repository task provider accepted a provider outside the claude family")
	}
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

func TestARepositoryTurnIsStatelessUnderItsGrant(t *testing.T) {
	f, ad := newFakeAIM(t)
	f.reply = `{"request_id":"r","status":"done","result":"ok"}`
	p := Packet{TaskID: "T-1", RunID: "R-1", Role: "backend", DeskID: "p-5", Vendor: "claude-ardi",
		WorkspaceID:      "gaos-t1-p-5-task-0123456789abcdef",
		RepositorySource: repositorySource{"o/r", "develop", "7d5e4e817a598e11511b323331f36cf4a3b29f32"},
		Parts:            []PacketPart{{Path: ".gaos/packet/task.md", Kind: KindTask, Body: "# T-1"}}}
	c, _, err := Screen(EgressPolicy{}, Target{Provider: "anthropic"}, p)
	if err != nil {
		t.Fatal(err)
	}
	cl, _, err := ad.activeClient(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = ad.repositoryTurn(context.Background(), cl, c, "")
	if len(f.bodies) != 1 {
		t.Fatalf("the gateway received %d chat bodies; want 1", len(f.bodies))
	}
	if b := f.bodies[0]; b.NewSession || b.SessionID != "" || !b.NoFallback || b.WorkspaceID != p.WorkspaceID || b.WorkspaceGrant == "" {
		t.Fatalf("a repository turn was sent as new_session=%v session=%q no_fallback=%v workspace=%q grant set=%v; ai-manager accepts a workspace grant only on a stateless, no-fallback request", b.NewSession, b.SessionID, b.NoFallback, b.WorkspaceID, b.WorkspaceGrant != "")
	}
}

func TestARepositoryTaskPacketCarriesNeitherTheDesksGoalNorAnotherCardsHandoff(t *testing.T) {
	s := NewMemStore(3)
	deskID := s.desks[0].ID
	s.desks[0].Goal = "Automate a Playwright case in another repository"
	s.mu.Lock()
	s.tasks = append(s.tasks, TaskRecord{ID: "repo-task-1", DedupKey: repositoryTaskPrefix + "abc", Status: StatusReady})
	s.artifacts["other-a1-handoff"] = ArtifactRecord{ID: "other-a1-handoff", Kind: ArtifactHandoff, TaskID: "other",
		DeskID: deskID, RunID: "other-a1", Attempt: 1, Body: "failed: model claude-opus-5-5-medium", CreatedAt: 1}
	pkt := s.freezePacketFor(s.desks[0], "repo-task-1", 1)
	s.mu.Unlock()
	for _, part := range pkt.Parts {
		if strings.Contains(part.Body, "Playwright") || strings.Contains(part.Body, "## Objective") {
			t.Fatalf("%s carries the desk's goal; a repository task has only its own description", part.Path)
		}
		if strings.Contains(part.Path, "-previous.md") || strings.Contains(part.Body, "claude-opus-5-5-medium") {
			t.Fatalf("%s carries another card's handoff or failure into a repository task", part.Path)
		}
	}
}

// The product's last workflow is the one a repository card joins (insertRepositoryBatch), so its
// goal is another task's instructions. A card a workflow planned still gets that goal.
func TestARepositoryTaskPacketCarriesNoGoalOfTheWorkflowItJoined(t *testing.T) {
	s := NewMemStore(3)
	s.mu.Lock()
	defer s.mu.Unlock()
	deskID := s.desks[0].ID
	s.workflowGoals = map[string]string{"wf-joined": "Automate a Playwright case in another repository"}
	s.tasks = append(s.tasks,
		TaskRecord{ID: "repo-task-1", DeskID: deskID, WorkflowID: "wf-joined", DedupKey: repositoryTaskPrefix + "abc", Status: StatusReady},
		TaskRecord{ID: "wf-joined-t-1", DeskID: deskID, WorkflowID: "wf-joined", Status: StatusReady})
	carries := func(taskID string) string {
		for _, part := range s.freezePacketFor(s.desks[0], taskID, 1).Parts {
			if strings.Contains(part.Body, "Playwright") {
				return part.Path
			}
		}
		return ""
	}
	if path := carries("repo-task-1"); path != "" {
		t.Fatalf("%s carries the goal of the workflow the card joined; a repository task has only its own description", path)
	}
	if carries("wf-joined-t-1") == "" {
		t.Fatal("a task its workflow planned lost the workflow's goal")
	}
}
