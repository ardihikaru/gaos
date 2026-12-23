package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// The provisioning half of the ai-manager client (M14.4). These are the only
// calls that use the admin key; chat never does (TC-284). Wire shapes:
// apps/ai-manager/docs/workspace-management.md §9.

// WorkspaceFile is one managed instruction file as the gateway receives it.
type WorkspaceFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// WorkspaceManifest is the worker's view of a provisioned workspace: names,
// sizes and hashes, never contents. Digest is the formula BlueprintDigest
// reproduces, so GAOS can compare without asking for contents.
type WorkspaceManifest struct {
	ID     string `json:"id"`
	Digest string `json:"manifest_digest"`
	Files  []struct {
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
	} `json:"files"`
	Created bool `json:"created"`
}

// ErrNotProvisioned: the worker has no such provisioned workspace (404).
var ErrNotProvisioned = fmt.Errorf("ai-manager: the workspace is not provisioned (404)")

// ErrPoolDisagrees: a vendor whose workspace lives on several accounts found
// them holding different files, or only some of them holding it (409, M16).
// Not drift in GAOS's record -- the sync repairs it by writing every member.
var ErrPoolDisagrees = fmt.Errorf("ai-manager: the pool's copies of the workspace disagree (409)")

func (c *AIMClient) admin(ctx context.Context, method, path string, body any) (int, []byte, error) {
	return c.adminUpTo(ctx, method, path, body, 1<<20)
}

// adminUpTo is admin with its own limit on the answer. A longer answer is cut at the limit.
func (c *AIMClient) adminUpTo(ctx context.Context, method, path string, body any, limit int64) (int, []byte, error) {
	// D-133: while the switch is off only a workspace's file list is read, which the drift check
	// of a turn already running needs (BR-39).
	if file, _, _ := strings.Cut(path, "?"); !c.switchedOn() && !(method == http.MethodGet && strings.HasPrefix(file, "/admin/workspaces/") && strings.HasSuffix(file, "/files")) {
		return 0, nil, errAIMOff
	}
	if c.Creds.AdminKey == "" {
		return 0, nil, fmt.Errorf("%w (GAOS_AIM_ADMIN_KEY_FILE): %s %s", ErrNoAdminKey, method, path)
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.Base, "/")+path, rd)
	if err != nil {
		return 0, nil, fmt.Errorf("ai-manager %s %s: %w", method, path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Creds.AdminKey)
	if ctx.Err() != nil { // the time went to an earlier call: nothing is learned about the gateway
		return 0, nil, noAnswer(true, method, path)
	}
	req, reached := traceConn(req)
	resp, err := c.client().Do(req)
	if err != nil {
		return 0, nil, noAnswer(reached(), method, path)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, limit))
	return resp.StatusCode, out, nil
}

// onVendor is the provider selector of an admin workspace call (M16). Claude
// is ai-manager's default and is never named, so a Claude-only deployment
// sends exactly what it sent before M16; any other vendor is ?provider=, and
// ai-manager fans the call out to every account of that vendor's pool.
func onVendor(vendor string) string {
	if vendor == "" || vendor == VendorClaude {
		return ""
	}
	return "?provider=" + url.QueryEscape(vendor)
}

// Provision creates the workspace on the worker and enables it for chat.
// Idempotent: an existing workspace answers 200 and changes nothing.
func (c *AIMClient) Provision(ctx context.Context, vendor, id string, files []WorkspaceFile) (WorkspaceManifest, error) {
	status, body, err := c.admin(ctx, http.MethodPost, "/admin/workspaces/provision"+onVendor(vendor),
		map[string]any{"id": id, "files": files, "active": true})
	if err != nil {
		return WorkspaceManifest{}, err
	}
	if status != http.StatusOK && status != http.StatusCreated {
		return WorkspaceManifest{}, statusError(status, body)
	}
	var r struct {
		Workspace WorkspaceManifest `json:"workspace"`
	}
	if json.Unmarshal(body, &r) != nil {
		return WorkspaceManifest{}, fmt.Errorf("ai-manager provision: unexpected reply")
	}
	return r.Workspace, nil
}

// Files reads a provisioned workspace's manifest.
func (c *AIMClient) Files(ctx context.Context, vendor, id string) (WorkspaceManifest, error) {
	status, body, err := c.admin(ctx, http.MethodGet, "/admin/workspaces/"+url.PathEscape(id)+"/files"+onVendor(vendor), nil)
	if err != nil {
		return WorkspaceManifest{}, err
	}
	if status == http.StatusNotFound {
		return WorkspaceManifest{}, ErrNotProvisioned
	}
	if status == http.StatusConflict && vendor != "" && vendor != VendorClaude {
		return WorkspaceManifest{}, fmt.Errorf("%w: %w", ErrPoolDisagrees, statusError(status, body))
	}
	if status != http.StatusOK {
		return WorkspaceManifest{}, statusError(status, body)
	}
	var m WorkspaceManifest
	return m, json.Unmarshal(body, &m)
}

// PutFiles replaces the managed files; with prune the folder holds exactly
// these. ifMatch makes the write conditional on the current digest (412).
func (c *AIMClient) PutFiles(ctx context.Context, vendor, id string, files []WorkspaceFile, prune bool, ifMatch string) (WorkspaceManifest, error) {
	status, body, err := c.admin(ctx, http.MethodPut, "/admin/workspaces/"+url.PathEscape(id)+"/files"+onVendor(vendor),
		map[string]any{"files": files, "prune": prune, "if_match": ifMatch})
	if err != nil {
		return WorkspaceManifest{}, err
	}
	if status != http.StatusOK {
		return WorkspaceManifest{}, statusError(status, body)
	}
	var m WorkspaceManifest
	return m, json.Unmarshal(body, &m)
}

// DeleteSession deletes one gateway session (D-082, a prune). The admin route
// proxies to the session worker: ai-claude-cli by default, ai-antigravity-cli
// with ?provider=antigravity, one shared store for every account. It answers
// bare sentinels only -- admin()'s own errors name the path, and the path
// names the session, which lets its holder continue the conversation.
func (c *AIMClient) DeleteSession(ctx context.Context, vendor, id string) error {
	if c.Creds.AdminKey == "" {
		return ErrNoAdminKey
	}
	code, _, err := c.admin(ctx, http.MethodDelete, "/admin/sessions/"+url.PathEscape(id)+onVendor(vendor), nil)
	switch {
	case errors.Is(err, errAIMOff): // names no session
		return errAIMOff
	case err != nil:
		return ErrGatewayTransient
	case code >= 200 && code < 300:
		return nil
	case code == http.StatusNotFound:
		return ErrSessionNotFound
	case code == http.StatusConflict:
		return ErrSessionBusy
	}
	return ErrGatewayTransient
}

// DeleteSession makes the adapter a SessionJanitor.
func (a *AIMAdapter) DeleteSession(ctx context.Context, vendor, id string) error {
	cl, _, err := a.activeClient(ctx, false)
	if err != nil {
		return ErrGatewayTransient
	}
	return cl.DeleteSession(ctx, vendor, id)
}
