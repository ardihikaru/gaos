package main

// The dashboard's public origin and base path (D-109, docs/designs/notify-links-contacts-automation-planner.md
// §3.3). A notification line carries GAOS's card link under it; unset, a line carries no GAOS link.

import (
	"net/url"
	"strings"
)

// parsePublicURL accepts an https URL with a host and no query, fragment or userinfo; http only for
// localhost. A trailing slash is trimmed. A refused value answers ok=false.
func parsePublicURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Contains(raw, "#") || strings.Contains(raw, "?") {
		return "", false
	}
	switch u.Scheme {
	case "https":
	case "http":
		if h := u.Hostname(); h != "localhost" && h != "127.0.0.1" {
			return "", false
		}
	default:
		return "", false
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.EscapedPath(), "/"), true
}

// cardURL is the link that opens a card's action (§4.1), or "" with no public URL.
func cardURL(base, taskID string) string {
	if base == "" || taskID == "" {
		return ""
	}
	return base + "/c/" + url.PathEscape(taskID)
}

// githubPRURL is a pull request's page.
func githubPRURL(owner, repo string, n int) string {
	if owner == "" || repo == "" || n <= 0 {
		return ""
	}
	return "https://github.com/" + owner + "/" + repo + "/pull/" + itoa(n)
}
