package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
)

type repositorySource struct {
	Repository string `json:"repository"`
	Branch     string `json:"branch"`
	Commit     string `json:"commit"`
}

func repositoryProvider() string {
	switch p := strings.TrimSpace(os.Getenv("GAOS_REPOSITORY_TASK_PROVIDER")); p {
	case "claude", "claude-ardi", "claude-personal":
		return p
	default:
		return ""
	}
}

func (s *MemStore) canStartRepositoryTaskLocked(productID, taskID string) error {
	task := s.taskByIDLocked(taskID)
	if task == nil || !strings.HasPrefix(task.DedupKey, repositoryTaskPrefix) {
		return nil
	}
	_, entry, ok := s.repositoryEntryLocked(*task)
	master := s.masterPtr(productID)
	if !ok || task.DeskID != productID || master == nil || s.replayAtSeq != liveMode || entry.State != "published" ||
		canonicalRepositoryTarget(*master, s.repositoryAllowed, entry.Repository) == "" {
		return reject("A live, linked repository task with a published GitHub issue is required.")
	}
	if _, ok := s.adapter.(*AIMAdapter); !ok || repositoryProvider() == "" {
		return reject("A verified repository agent worker is not configured.")
	}
	return nil
}

func repositoryGrant(cl *AIMClient, p Packet) string {
	mac := hmac.New(sha256.New, []byte(cl.Creds.AdminKey))
	_, _ = mac.Write([]byte("gaos-repository-workspace\x00" + p.WorkspaceID + "\x00" + p.RepositorySource.Commit))
	return hex.EncodeToString(mac.Sum(nil))
}

func (a *AIMAdapter) prepareRepositoryCheckout(ctx context.Context, p Packet, version BlueprintVersion) error {
	cl, _, err := a.activeClient(ctx, false)
	if err != nil {
		return err
	}
	files := make([]WorkspaceFile, 0, len(version.Files))
	for _, f := range version.Files {
		files = append(files, WorkspaceFile{Path: f.Path, Content: f.Content})
	}
	grant := repositoryGrant(cl, p)
	hash := sha256.Sum256([]byte(grant))
	source := struct {
		repositorySource
		ProofHash string `json:"proof_hash"`
	}{p.RepositorySource, hex.EncodeToString(hash[:])}
	status, body, err := cl.admin(ctx, http.MethodPost, "/admin/workspaces/provision"+onVendor(p.Vendor),
		map[string]any{"id": p.WorkspaceID, "files": files, "source": source, "active": true})
	if err != nil {
		return err
	}
	if status != http.StatusOK && status != http.StatusCreated {
		return statusError(status, body)
	}
	var reply struct {
		Workspace struct {
			WorkspaceManifest
			Source repositorySource `json:"source"`
		}
	}
	if json.Unmarshal(body, &reply) != nil || reply.Workspace.ID != p.WorkspaceID ||
		reply.Workspace.Source != p.RepositorySource {
		return errors.New("the worker did not confirm the pinned repository checkout")
	}
	if len(files) > 0 && reply.Workspace.Digest != version.Digest {
		return errors.New("the repository workspace did not confirm the current Blueprint")
	}
	return nil
}

func (a *AIMAdapter) repositoryTurn(ctx context.Context, cl *AIMClient, c Cleared, sessionID string) (Attempt, error) {
	p := c.Packet()
	if sessionID != "" || p.Answer != nil {
		return Attempt{}, reject("Repository tasks require a fresh turn in their verified checkout.")
	}
	requestID := a.RequestIDFor(p.RunID)
	prompt := RenderPrompt(c)
	req := ChatRequest{Prompt: prompt, Caller: "gaos", WorkspaceID: p.WorkspaceID,
		Provider: p.Vendor, NoFallback: true, WorkspaceGrant: repositoryGrant(cl, p),
		// ai-manager refuses a workspace_id without a session to hold it (400), and a
		// repository task is always a fresh turn: found live, 2026-12-18.
		NewSession: true}
	if err := a.submitWith(ctx, cl, requestID, req, nil); err != nil {
		return Attempt{}, err
	}
	att, err, _ := a.pollWith(ctx, cl, c, requestID)
	att.Prompt, att.Provider = prompt, p.Vendor
	return att, err
}
