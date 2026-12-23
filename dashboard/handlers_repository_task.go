package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

type repositoryTaskView struct {
	Product, RequestID string
	Repos              []string
	Batch              *repositoryTaskBatch
}

func randomRepositoryRequest() string {
	var bytes [16]byte
	_, _ = rand.Read(bytes[:])
	return hex.EncodeToString(bytes[:])
}

func (s *server) repositoryTaskAccess(w http.ResponseWriter, r *http.Request) (*ArcadeStore, session, bool) {
	account, signedIn := sessionOf(r)
	store, durable := s.store.(*ArcadeStore)
	switch {
	case !signedIn:
		s.failStatus(w, r, reject("Sign in to the back office."), http.StatusUnauthorized)
	case account.ReadOnly:
		s.failStatus(w, r, reject(msgReadOnly), http.StatusForbidden)
	case !durable || s.repositoryIssues == nil:
		s.failStatus(w, r, reject("Repository task creation is unavailable."), http.StatusServiceUnavailable)
	default:
		return store, account, true
	}
	return nil, session{}, false
}

func (s *server) repositoryTaskRepos(ctx context.Context, id string) []string {
	if s.repositoryIssues == nil {
		return nil
	}
	m, err := s.store.Master(ctx, id)
	if err != nil {
		return nil
	}
	var choices []string
	for _, repo := range m.Repos {
		if canonical := canonicalRepositoryTarget(m, s.repositoryIssues.allowed, repo); canonical != "" {
			choices = append(choices, canonical)
		}
	}
	return choices
}

func (s *server) handleRepositoryTaskOpen(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.repositoryTaskAccess(w, r); !ok {
		return
	}
	id := r.PathValue("id")
	repos := s.repositoryTaskRepos(r.Context(), id)
	if len(repos) == 0 {
		s.failStatus(w, r, reject("This product has no eligible GitHub repositories."), http.StatusUnprocessableEntity)
		return
	}
	v, _ := s.newView(r)
	v.RepositoryTask = &repositoryTaskView{Product: id, Repos: repos, RequestID: randomRepositoryRequest()}
	s.rend.Render(w, http.StatusOK, "repository-task-sheet", v)
}

func readRepositoryInput(w http.ResponseWriter, r *http.Request) (repositoryTaskInput, string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var in repositoryTaskInput
	key := r.Header.Get("Idempotency-Key")
	if !wantsHTMX(r) {
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			return in, "", reject("Send the request as application/json.")
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&in); err != nil || decoder.Decode(new(any)) != io.EOF {
			return in, "", reject("Send a valid repository task request.")
		}
		return in, key, nil
	}
	if err := r.ParseForm(); err != nil {
		return in, "", reject("The form could not be read.")
	}
	in.Title, in.Description = r.PostForm.Get("title"), r.PostForm.Get("description")
	for _, repo := range r.PostForm["repo"] {
		in.Targets = append(in.Targets, repositoryTaskTarget{Repository: repo, Branch: r.PostForm.Get("branch." + repo)})
	}
	return in, r.PostForm.Get("key"), nil
}

func (s *server) handleRepositoryTaskCreate(w http.ResponseWriter, r *http.Request) {
	store, account, ok := s.repositoryTaskAccess(w, r)
	if !ok {
		return
	}
	in, key, err := readRepositoryInput(w, r)
	if err != nil || !repositoryRequestID.MatchString(key) {
		s.failStatus(w, r, reject("A valid task request and idempotency key are required."), http.StatusBadRequest)
		return
	}
	in, digest, err := normalizeRepositoryTask(in)
	if err != nil {
		s.failStatus(w, r, err, http.StatusUnprocessableEntity)
		return
	}
	product := r.PathValue("id")
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	id := shortHash(product+"\x00"+account.Email+"\x00"+key, 32)
	batch, present := store.repositoryBatch(id)
	if !present {
		batch, err = s.newRepositoryBatch(ctx, store, id, product, account.Email, digest, in)
		if err != nil {
			s.repositoryTaskError(w, r, err)
			return
		}
	}
	if batch.Digest != digest {
		s.failStatus(w, r, reject("This request key was already used with different task details."), http.StatusConflict)
		return
	}
	for i, entry := range batch.Entries {
		if entry.State == "pending" && ctx.Err() == nil {
			batch = s.publishRepositoryIssue(ctx, store, batch, i)
		}
	}
	status := http.StatusCreated
	if present {
		status = http.StatusOK
	}
	s.renderRepositoryReceipt(w, r, batch, status)
}

func (s *server) newRepositoryBatch(ctx context.Context, store *ArcadeStore, id, product, actor, digest string, in repositoryTaskInput) (repositoryTaskBatch, error) {
	master, err := store.Master(ctx, product)
	if err != nil {
		return repositoryTaskBatch{}, err
	}
	batch := repositoryTaskBatch{ID: id, Product: product, Actor: actor, Digest: digest,
		Title: in.Title, Description: in.Description, Created: time.Now().Unix()}
	for _, target := range in.Targets {
		target.Repository = canonicalRepositoryTarget(master, s.repositoryIssues.allowed, target.Repository)
		if target.Repository == "" {
			return repositoryTaskBatch{}, reject("A selected repository is not enabled for this product.")
		}
		commit, err := s.repositoryIssues.branchCommit(ctx, target.Repository, target.Branch)
		if err != nil {
			return repositoryTaskBatch{}, err
		}
		card := "repo-task-" + shortHash(id+"\x00"+target.Repository, 24)
		batch.Entries = append(batch.Entries, repositoryTaskEntry{repositoryTaskTarget: target, Card: card, Commit: commit, State: "pending"})
	}
	return store.insertRepositoryBatch(ctx, batch, s.repositoryIssues.allowed)
}

func (s *server) publishRepositoryIssue(ctx context.Context, store *ArcadeStore, batch repositoryTaskBatch, index int) repositoryTaskBatch {
	writer := s.repositoryIssues
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if fresh, ok := store.repositoryBatch(batch.ID); ok {
		batch = fresh
	}
	entry := batch.Entries[index]
	if entry.State != "pending" && entry.State != "rejected" {
		return batch
	}
	if entry.LastTry > time.Now().Add(-time.Minute).Unix() {
		return batch
	}
	login, err := writer.github.selfLogin(ctx)
	if err != nil {
		return batch
	}
	claim := entry
	claim.State, claim.Writer, claim.Attempt, claim.LastTry = "claimed", login, randomRepositoryRequest(), time.Now().Unix()
	next, err := store.changeRepositoryEntry(ctx, batch.ID, index, entry.State, entry.Attempt, claim, writer.allowed)
	if err != nil {
		return batch
	}
	claim.State, claim.Issue = writer.createIssue(ctx, next, claim)
	commit, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()
	if updated, err := store.changeRepositoryEntry(commit, batch.ID, index, "claimed", claim.Attempt, claim, writer.allowed); err == nil {
		return updated
	}
	return next
}

func (s *server) repositoryTaskError(w http.ResponseWriter, r *http.Request, err error) {
	var app *apiCardErr
	switch {
	case errors.As(err, &app):
		s.failStatus(w, r, reject(app.Reason), app.Status)
	case errors.Is(err, ErrNotFound):
		s.failStatus(w, r, reject("Repository task not found."), http.StatusNotFound)
	case errors.Is(err, ErrRejected):
		s.failStatus(w, r, err, http.StatusUnprocessableEntity)
	default:
		s.failStatus(w, r, reject("The repository task operation could not be committed."), http.StatusServiceUnavailable)
	}
}

func (s *server) handleRepositoryTaskReceipt(w http.ResponseWriter, r *http.Request) {
	store, account, ok := s.repositoryTaskAccess(w, r)
	if !ok {
		return
	}
	batch, ok := store.repositoryBatch(r.PathValue("batch"))
	if !ok || batch.Product != r.PathValue("id") || batch.Actor != account.Email {
		s.repositoryTaskError(w, r, ErrNotFound)
		return
	}
	if r.Method == http.MethodPost {
		index := atoiDefault(r.PathValue("index"), -1)
		if index < 0 || index >= len(batch.Entries) {
			s.repositoryTaskError(w, r, ErrNotFound)
			return
		}
		if r.PathValue("action") == "retry" {
			batch = s.publishRepositoryIssue(r.Context(), store, batch, index)
		} else if r.PathValue("action") == "reconcile" {
			number := atoiDefault(r.URL.Query().Get("issue"), 0)
			if wantsHTMX(r) {
				r.Body = http.MaxBytesReader(w, r.Body, 2048)
				if r.ParseForm() == nil {
					number = atoiDefault(r.PostForm.Get("issue"), 0)
				}
			}
			var err error
			batch, err = s.reconcileRepositoryIssue(r.Context(), store, batch, index, number)
			if err != nil {
				s.repositoryTaskError(w, r, err)
				return
			}
		} else {
			s.repositoryTaskError(w, r, ErrNotFound)
			return
		}
	}
	s.renderRepositoryReceipt(w, r, batch, http.StatusOK)
}

func (s *server) reconcileRepositoryIssue(ctx context.Context, store *ArcadeStore, batch repositoryTaskBatch, index, number int) (repositoryTaskBatch, error) {
	writer := s.repositoryIssues
	writer.mu.Lock()
	defer writer.mu.Unlock()
	batch, _ = store.repositoryBatch(batch.ID)
	entry := batch.Entries[index]
	if number < 1 || (entry.State != "claimed" && entry.State != "uncertain") {
		return batch, reject("Enter the existing GitHub issue number for an uncertain publication.")
	}
	if !writer.allowed[strings.ToLower(entry.Repository)] {
		return batch, reject("This repository is no longer enabled.")
	}
	if err := writer.reconcileIssue(ctx, entry, number); err != nil {
		return batch, err
	}
	old := entry.State
	entry.State, entry.Issue = "published", number
	return store.changeRepositoryEntry(ctx, batch.ID, index, old, entry.Attempt, entry, writer.allowed)
}

// withoutPR leaves the pull request's record out of the receipt: it is GAOS's own bookkeeping.
func withoutPR(entries []repositoryTaskEntry) []repositoryTaskEntry {
	out := append([]repositoryTaskEntry(nil), entries...)
	for i := range out {
		out[i].PR = nil
	}
	return out
}

func (s *server) renderRepositoryReceipt(w http.ResponseWriter, r *http.Request, b repositoryTaskBatch, status int) {
	w.Header().Set("Cache-Control", "no-store")
	if !wantsHTMX(r) {
		writeBoardJSON(w, status, map[string]any{"batch": b.ID, "tasks": withoutPR(b.Entries)})
		return
	}
	v, _ := s.newView(r)
	v.RepositoryTask = &repositoryTaskView{Product: b.Product, Batch: &b}
	if slug, ok := s.productSlug(r.Context(), b.Product); ok {
		if board, err := s.buildBoardView(r, b.Product, slug); err == nil {
			v.BoardLive = boardLive(board, r)
		}
	}
	s.rend.RenderWithChrome(w, "repository-task-result", v)
}
