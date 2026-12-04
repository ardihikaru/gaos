package main

// Repository identity for more than one forge (D-113, docs/designs/gitlab-forge.md §4.1).
//
// An entry is either a GitHub "owner/repo" pair, exactly the language of the
// old defectRepo regexp, or a GitLab "<host>/<namespace…>/<project>" path on
// the one configured GitLab host. Until a GitLab host is configured (PR 2 of
// the design adds GAOS_GITLAB_HOST) no GitLab entry parses, so every entry
// behaves as before.

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const (
	forgeGitHub = "github"
	forgeGitLab = "gitlab"

	gitLabEntryMax    = 200 // the Brain Town consumer's field cap (braintown_consumer.go btConsumerFieldMax)
	gitLabMaxSegments = 20
)

var (
	// githubRepoRe is the old defectRepo language, unchanged.
	githubRepoRe = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,100}/[A-Za-z0-9_.\-]{1,100}$`)
	// gitLabSegmentRe is one namespace or project segment of a GitLab path.
	gitLabSegmentRe = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,100}$`)
	// githubPRURLPattern finds GitHub pull-request links in free text (the PR template).
	githubPRURLPattern = regexp.MustCompile(`https://github\.com/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/pull/[0-9]+`)
)

// configuredGitLabHost returns the one GitLab host GAOS may talk to; "" means
// GitLab is off. It is a variable so that PR 2 can read GAOS_GITLAB_HOST and
// tests can set a host; in this release nothing sets it.
var configuredGitLabHost = func() string { return "" }

// RepoRef is a parsed repository entry.
type RepoRef struct {
	Forge string // forgeGitHub or forgeGitLab
	Host  string // "github.com" or the GitLab host, lower-cased
	Path  string // "owner/repo", or "group/sub/project"
}

// parseRepo classifies an entry. The entry is not trimmed: a caller that reads
// it from a form trims first.
func parseRepo(entry string) (RepoRef, bool) {
	if host := strings.ToLower(configuredGitLabHost()); host != "" {
		if first, rest, ok := strings.Cut(entry, "/"); ok && strings.EqualFold(first, host) {
			return parseGitLabPath(host, entry, rest)
		}
	}
	if !githubRepoRe.MatchString(entry) {
		return RepoRef{}, false
	}
	return RepoRef{Forge: forgeGitHub, Host: "github.com", Path: entry}, true
}

func parseGitLabPath(host, entry, path string) (RepoRef, bool) {
	if len(entry) > gitLabEntryMax {
		return RepoRef{}, false
	}
	segs := strings.Split(path, "/")
	if len(segs) < 2 || len(segs) > gitLabMaxSegments {
		return RepoRef{}, false
	}
	for _, s := range segs {
		if !gitLabSegmentRe.MatchString(s) || s == "." || s == ".." || strings.HasPrefix(s, "-") {
			return RepoRef{}, false
		}
	}
	return RepoRef{Forge: forgeGitLab, Host: host, Path: path}, true
}

// repoOK reports whether an entry parses; it replaces defectRepo.MatchString.
func repoOK(entry string) bool {
	_, ok := parseRepo(entry)
	return ok
}

// splitRepoEntry splits a parsed entry at its last "/": for GitHub the owner and
// the name, for GitLab "host/namespace…" and the project, so that
// owner+"/"+repo always gives the entry back.
func splitRepoEntry(entry string) (string, string, bool) {
	if !repoOK(entry) {
		return "", "", false
	}
	i := strings.LastIndex(entry, "/")
	return entry[:i], entry[i+1:], true
}

// prWebURL is a pull request's page; "" when the entry or the number is not valid.
func prWebURL(entry string, n int) string {
	ref, ok := parseRepo(entry)
	if !ok || n <= 0 {
		return ""
	}
	if ref.Forge == forgeGitLab {
		return "https://" + ref.Host + "/" + ref.Path + "/-/merge_requests/" + strconv.Itoa(n)
	}
	return "https://github.com/" + entry + "/pull/" + strconv.Itoa(n)
}

// parsePRURL reads a pull request's page on github.com or on the configured
// GitLab host, and nothing else: https only, no user info, no query, no fragment.
func parsePRURL(raw string) (entry string, n int, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", 0, false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	var candidate, num string
	switch host := strings.ToLower(configuredGitLabHost()); {
	case u.Host == "github.com":
		if len(parts) != 4 || parts[2] != "pull" {
			return "", 0, false
		}
		candidate, num = parts[0]+"/"+parts[1], parts[3]
	case host != "" && strings.EqualFold(u.Host, host):
		k := len(parts)
		if k < 5 || parts[k-3] != "-" || parts[k-2] != "merge_requests" {
			return "", 0, false
		}
		candidate, num = host+"/"+strings.Join(parts[:k-3], "/"), parts[k-1]
	default:
		return "", 0, false
	}
	v, err := strconv.Atoi(num)
	if err != nil || v <= 0 || !repoOK(candidate) {
		return "", 0, false
	}
	return candidate, v, true
}

// prURLsIn finds the pull-request links in one line of free text, for the
// forges GAOS knows.
func prURLsIn(line string) []string {
	out := githubPRURLPattern.FindAllString(line, -1)
	if host := configuredGitLabHost(); host != "" {
		re := regexp.MustCompile(`https://` + regexp.QuoteMeta(host) + `/[A-Za-z0-9_./-]+/-/merge_requests/[0-9]+`)
		out = append(out, re.FindAllString(line, -1)...)
	}
	return out
}

// prPageURL is prWebURL for callers that built the GitHub address without
// validating the entry (the write-back, the auto-fix row, the notification
// links): a GitLab entry gets its merge-request page, anything else today's
// GitHub address, so their output is unchanged for every GitHub entry.
func prPageURL(entry string, n int) string {
	if ref, ok := parseRepo(entry); ok && ref.Forge == forgeGitLab {
		return prWebURL(entry, n)
	}
	return "https://github.com/" + entry + "/pull/" + strconv.Itoa(n)
}
