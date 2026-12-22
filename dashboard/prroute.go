package main

import (
	"context"
	"strings"
)

// The reviewer roles (D-135, docs/designs/pr-reviewer-split.md section 3). A pull request still has
// exactly one reviewer card and its job key stays "pr-reviewer"; only the card's Role varies, chosen
// from the pull request's changed files. The legacy role stays: it is what the API, a failed file
// read and the at-merge review plan, and an assignment of it covers all three.
const (
	roleReviewerLegacy = "pr-reviewer"
	roleReviewerBE     = "pr-reviewer-be"
	roleReviewerFE     = "pr-reviewer-fe"
	roleReviewerAuto   = "pr-reviewer-auto"
)

// reviewerRoles is the four reviewer roles, in the order an unassigned card falls back through them.
var reviewerRoles = []string{roleReviewerLegacy, roleReviewerBE, roleReviewerFE, roleReviewerAuto}

// isPRReviewerRole reports whether role is the legacy reviewer or one of the three classified ones.
func isPRReviewerRole(role string) bool {
	switch role {
	case roleReviewerLegacy, roleReviewerBE, roleReviewerFE, roleReviewerAuto:
		return true
	}
	return false
}

// isClassifiedReviewerRole reports whether role is one of the three roles classifyReviewer returns.
func isClassifiedReviewerRole(role string) bool {
	return role == roleReviewerBE || role == roleReviewerFE || role == roleReviewerAuto
}

// File classes of the routing table (section 3.2, amendment A2).
const (
	fileClassNone = ""
	fileClassAuto = "auto"
	fileClassCI   = "ci"
	fileClassBE   = "be"
	fileClassFE   = "fe"
)

var reviewerBEExt = map[string]bool{".go": true, ".sql": true, ".py": true, ".java": true, ".kt": true, ".cs": true,
	".rb": true, ".rs": true, ".php": true, ".c": true, ".cpp": true, ".proto": true, ".graphql": true}

var reviewerFEExt = map[string]bool{".html": true, ".css": true, ".scss": true, ".less": true, ".js": true, ".mjs": true,
	".jsx": true, ".ts": true, ".tsx": true, ".vue": true, ".svelte": true}

// reviewerFileClass is the class of one changed path, by the first matching row: automation (the
// repository's automation directory, a tests path segment, a spec file), CI and build files, backend
// code, frontend code. Anything else is ignored.
func reviewerFileClass(p, autoDir string) string {
	p = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(p), "./"))
	if p == "" {
		return fileClassNone
	}
	parts := strings.Split(p, "/")
	base := parts[len(parts)-1]
	ext := ""
	if i := strings.LastIndexByte(base, '.'); i >= 0 {
		ext = base[i:]
	}
	if d := strings.Trim(strings.ToLower(autoDir), "/"); d != "" && (p == d || strings.HasPrefix(p, d+"/")) {
		return fileClassAuto
	}
	for _, seg := range parts[:len(parts)-1] {
		switch seg {
		case "e2e", "tests", "test", "__tests__":
			return fileClassAuto
		}
	}
	if strings.Contains(base, ".spec.") || strings.Contains(base, ".cy.") {
		return fileClassAuto
	}
	if ext == ".sh" || base == "dockerfile" || strings.HasPrefix(base, "dockerfile.") || base == "makefile" ||
		strings.HasPrefix(p, ".github/workflows/") || base == ".gitlab-ci.yml" || strings.HasPrefix(p, ".gitlab/") {
		return fileClassCI
	}
	if reviewerBEExt[ext] {
		return fileClassBE
	}
	if reviewerFEExt[ext] {
		return fileClassFE
	}
	return fileClassNone
}

// classifyReviewer picks the reviewer role of a pull request from its changed files. A repository of
// kind be or fe, or an automation-only repository, decides it outright. Otherwise: be if any file is
// backend code (a padded diff cannot move backend code away from the policy-bearing lens); else
// auto if any file is a CI or build file; else the larger of fe and auto, ties going to fe; a pull
// request with nothing classified is be.
func classifyReviewer(files []ghFile, repoKind, autoDir string, automationRepo bool) string {
	if repoKind == RepoKindBE {
		return roleReviewerBE
	}
	if repoKind == RepoKindFE { // D-143: whatever files changed
		return roleReviewerFE
	}
	if automationRepo {
		return roleReviewerAuto
	}
	var be, fe, auto, ci int
	for _, f := range files {
		c := reviewerFileClass(f.Filename, autoDir)
		if c == fileClassNone && f.PreviousFilename != "" {
			c = reviewerFileClass(f.PreviousFilename, autoDir)
		}
		switch c {
		case fileClassBE:
			be++
		case fileClassFE:
			fe++
		case fileClassAuto:
			auto++
		case fileClassCI:
			ci++
		}
	}
	switch {
	case be > 0:
		return roleReviewerBE
	case ci > 0:
		return roleReviewerAuto
	case fe == 0 && auto == 0:
		return roleReviewerBE
	case auto > fe:
		return roleReviewerAuto
	}
	return roleReviewerFE
}

// policyKindFor is the coding policy catalog a reviewer card is given (D-136, D-143): the repository
// decides first, be or fe by its kind and auto when it is automation-only, so a card the assignment gate
// re-roled keeps its repository's policy. Otherwise the card's final role decides, fe for the frontend
// reviewer and auto for the automation reviewer. Every other case is "" and gets no policy, as before: the backend or the
// legacy reviewer on a repository that is not of kind be, and a card with no role.
func policyKindFor(repoKind string, automationOnly bool, role string) string {
	switch {
	case repoKind == RepoKindBE:
		return policyKindBE
	case repoKind == RepoKindFE:
		return policyKindFE
	case automationOnly:
		return policyKindAuto
	}
	switch role {
	case roleReviewerFE:
		return policyKindFE
	case roleReviewerAuto:
		return policyKindAuto
	}
	return ""
}

// cardRole is the role of the reviewer card planned under key, which is its final role after the
// assignment gate; "" when it is not found. Every path that fills a reviewer's context uses it or the
// card's own role, so the planning and the warm pass after a restart agree.
func (f *prFlow) cardRole(ctx context.Context, productID, key string) string {
	cards, err := f.st.PRCards(ctx, productID)
	if err != nil {
		return ""
	}
	for _, c := range cards {
		if c.DedupKey == key {
			return c.Role
		}
	}
	return ""
}

// classifyReviewerRole reads the changed files once, before the cards are planned and outside the
// store lock, and sets ev.ReviewerRole. A transient read retries the event (the rule classifyQA
// follows); any other error leaves the role empty, which plans the legacy reviewer.
func (f *prFlow) classifyReviewerRole(ctx context.Context, m Master, ev *PREvent) (flowOutcome, bool) {
	entry := ev.Org + "/" + ev.Repo
	if ev.Type != prTypeOpened || ev.Draft || !forgeHas(f.gh, entry) {
		return flowDone, false
	}
	kind := repoKindFor(m, ev.Org, ev.Repo)
	autoOnly := automationOnly(m.AutoFix, entry)
	if kind == RepoKindBE || kind == RepoKindFE || autoOnly {
		ev.ReviewerRole = classifyReviewer(nil, kind, "", autoOnly)
		return flowDone, false
	}
	files, err := f.gh.pullFiles(ctx, ev.Org, ev.Repo, ev.PRNumber)
	switch {
	case err != nil && lookupTransient(err):
		f.logf("prflow: reviewer-classify read %s; retrying", ghErrorClass(err))
		return flowRetry, true
	case err != nil:
		return flowDone, false
	}
	ev.ReviewerRole = classifyReviewer(files, kind, automationDir(m.AutoFix, entry), false)
	return flowDone, false
}
