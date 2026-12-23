package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
)

// Reading a repository card's checkout from its worker (D-155, docs/designs/repository-task-pr.md §3.2).

// checkoutFile is one path of the checkout as the worker reports it.
type checkoutFile struct {
	Path    string `json:"path"`
	Mode    string `json:"mode"`
	SHA     string `json:"sha"`
	Size    int64  `json:"size"`
	Missing bool   `json:"missing"`
	Content []byte `json:"content"`
}

type checkoutListing struct {
	Files        []checkoutFile `json:"files"`
	Ignored      []string       `json:"ignored"`
	IgnoredCount int            `json:"ignoredCount"`
}

// checkoutPlace says where a card's checkout is.
type checkoutPlace struct{ Vendor, Workspace, Commit string }

const checkoutMaxAnswer = 8 << 20

// repoPRError is a failure the operator is told about: a reason code of §3.6 and its sentence.
// It never holds text from GitHub, the worker or a file.
type repoPRError struct{ Code, Text string }

func (e *repoPRError) Error() string { return e.Code }

func workerUnread(text string) error { return &repoPRError{"worker-unread", text} }

// readCheckout asks the worker for the list of the checkout, or for the given paths.
func (a *AIMAdapter) readCheckout(ctx context.Context, at checkoutPlace, paths []string, content bool) (checkoutListing, error) {
	var out checkoutListing
	cl, _, err := a.activeClient(ctx, false)
	if err != nil {
		return out, workerUnread("The worker did not answer.")
	}
	status, body, err := cl.adminUpTo(ctx, http.MethodPost, "/admin/workspaces/"+url.PathEscape(at.Workspace)+"/checkout"+onVendor(at.Vendor),
		map[string]any{"grant": repositoryGrantFor(cl, at.Workspace, at.Commit), "paths": paths, "content": content}, checkoutMaxAnswer+1)
	if errors.Is(err, errAIMOff) {
		return out, workerUnread("AI is switched off for GAOS, so the worker is not asked.")
	}
	if err != nil {
		return out, workerUnread("The worker did not answer.")
	}
	if status != http.StatusOK {
		var e struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(body, &e)
		switch {
		case e.Code == "no-checkout":
			return out, workerUnread("The checkout is gone from the worker. Run the card again.")
		case e.Code == "bad-grant":
			return out, workerUnread("The worker refused GAOS's key for this checkout. Run the card again.")
		case e.Code == "too-large":
			return out, workerUnread("The checkout has too many or too large files.")
		case e.Code == "timeout":
			return out, workerUnread("Reading the checkout took too long.")
		case status == http.StatusNotFound:
			return out, workerUnread("The worker does not support this yet. Update ai-manager and the worker.")
		}
		return out, workerUnread("The worker did not answer.")
	}
	if len(body) > checkoutMaxAnswer {
		return out, workerUnread("The checkout has too many or too large files.")
	}
	if json.Unmarshal(body, &out) != nil {
		return out, workerUnread("The worker's answer could not be read.")
	}
	return out, nil
}
