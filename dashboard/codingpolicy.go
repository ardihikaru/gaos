package main

import (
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

// External coding policy catalog client for PR reviewers (docs/designs/pr-coding-policy.md).
//
// Opt-in per instance and per kind (docs/designs/policy-url-per-kind.md): each kind has its own URL,
// GAOS_CODING_POLICY_URL being the backend one. When configured and a pull
// request targets a backend repository (RepoKindBE), GAOS fetches the active
// coding policy catalog from the configured documentation endpoint, caches it
// briefly in memory, and attaches a compact Markdown context part to the
// pr-reviewer packet. Non-backend repositories (fullstack or unset) receive no
// backend coding policy (TBD).

const (
	codingPolicyPacketPath = ".gaos/packet/context/coding-policy.md"
	codingPolicyHeading    = "# Coding Policy Catalog (Authoritative Reference)"
	codingPolicyCacheTTL   = 5 * time.Minute
	codingPolicyCacheMax   = 64
	codingPolicyMaxHTTP    = 1 << 20  // 1 MiB
	codingPolicyMaxBytes   = 48 << 10 // D-143: every catalog keeps its expected fixes
	codingPolicyTimeout    = 5 * time.Second
)

// The catalog kinds a reviewer can ask for (D-136). be is the repository kind RepoKindBE; fe and auto
// follow the reviewer role chosen from the changed files (policyKindFor). A kind is requested only when
// the operator set its own URL, so turning it on is a choice.
const (
	policyKindBE   = RepoKindBE
	policyKindFE   = "fe"
	policyKindAuto = "auto"
)

// codingPolicyEntry is one policy rule returned by the catalog endpoint.
type codingPolicyEntry struct {
	ID                string   `json:"id"`
	Series            string   `json:"series"`
	Title             string   `json:"title"`
	Severity          string   `json:"severity"`
	ViolationSeverity string   `json:"violation_severity"`
	Scope             []string `json:"scope"`
	Summary           string   `json:"summary"`
	ExpectedFix       string   `json:"expected_fix"`
	Examples          string   `json:"examples"`
	DetectionCue      string   `json:"detection_cue"`
	DocsURL           string   `json:"docs_url"`
	Status            string   `json:"status"`
}

// active reports whether the policy may be cited.
func (p codingPolicyEntry) active() bool {
	return p.Status == "" || strings.EqualFold(p.Status, "active")
}

// codingPolicyCatalog is the JSON response from the coding policy catalog API.
type codingPolicyCatalog struct {
	OK          bool                `json:"ok"`
	Stack       string              `json:"stack"`
	Status      string              `json:"status"`
	Language    string              `json:"language"`
	Version     string              `json:"version"`
	Updated     string              `json:"updated"`
	DocsBaseURL string              `json:"docs_base_url"`
	Total       int                 `json:"total"`
	Policies    []codingPolicyEntry `json:"policies"`
}

type codingPolicyCacheItem struct {
	cat       *codingPolicyCatalog
	fetchedAt time.Time
}

// policyEndpoint is where one kind's catalog is read, and the only token ever sent there.
type policyEndpoint struct {
	url   string // catalog URL
	token string // optional Bearer token for that URL
}

// policyEnvs names the environment variables of each kind. A token file wins over a token value.
var policyEnvs = []struct{ kind, url, tokenFile, token string }{
	// Backend (Go) policies.
	{policyKindBE, "GAOS_CODING_POLICY_URL", "GAOS_CODING_POLICY_TOKEN_FILE", "GAOS_CODING_POLICY_TOKEN"},
	// Frontend (Minimal CC) policies.
	{policyKindFE, "GAOS_MINIMAL_CC_POLICY_URL", "GAOS_MINIMAL_CC_POLICY_TOKEN_FILE", "GAOS_MINIMAL_CC_POLICY_TOKEN"},
	// Automation policies.
	{policyKindAuto, "GAOS_AUTOMATION_POLICY_URL", "GAOS_AUTOMATION_POLICY_TOKEN_FILE", "GAOS_AUTOMATION_POLICY_TOKEN"},
}

// codingPolicyClient fetches and caches coding policy catalogs over HTTP.
type codingPolicyClient struct {
	// endpoints holds one entry per kind that is turned on.
	endpoints map[string]policyEndpoint
	httpCli   *http.Client
	logf      func(string, ...any)
	now       func() time.Time

	mu    sync.Mutex
	cache map[string]codingPolicyCacheItem
	order []string
}

// kindEnabled reports whether the client may request a catalog of kind: only a kind with its own URL.
// It is safe on a nil client.
func (c *codingPolicyClient) kindEnabled(kind string) bool {
	if c == nil {
		return false
	}
	_, ok := c.endpoints[kind]
	return ok
}

// setEndpoint turns kind on at rawURL; an empty URL leaves the kind off.
func (c *codingPolicyClient) setEndpoint(kind, rawURL, token string) {
	if rawURL = strings.TrimSpace(rawURL); rawURL != "" {
		c.endpoints[kind] = policyEndpoint{url: rawURL, token: strings.TrimSpace(token)}
	}
}

// safePolicyURL is a catalog URL fit for the packet: one line of an http or https URL with a host and
// no space or control character; anything else is "" and the field is not rendered.
func safePolicyURL(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	for _, r := range s {
		if r <= 0x20 || r == 0x7f {
			return ""
		}
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return s
}

// newCodingPolicyClientFromEnv builds a coding policy client from environment
// variables, or returns nil when no kind has a usable URL.
//
// Each kind fails closed on its own: an invalid URL, or a token file that is unreadable or a directory,
// turns that kind off (and logs the error class) rather than silently downgrading to unauthenticated
// requests.
func newCodingPolicyClientFromEnv(logf func(string, ...any)) *codingPolicyClient {
	// A nil logger is replaced, so the calls below never panic.
	if logf == nil {
		logf = func(string, ...any) {}
	}
	// The retired switch is named once, so an upgraded instance learns why fe or auto went quiet.
	if strings.TrimSpace(os.Getenv("GAOS_CODING_POLICY_KINDS")) != "" {
		logf("codingpolicy: GAOS_CODING_POLICY_KINDS is no longer read; set GAOS_MINIMAL_CC_POLICY_URL or GAOS_AUTOMATION_POLICY_URL")
	}
	c := newCodingPolicyClient("", "", logf)
	for _, env := range policyEnvs {
		// No URL means this kind is off.
		rawURL := strings.TrimSpace(os.Getenv(env.url))
		if rawURL == "" {
			continue
		}
		// Only an http or https URL with a host is accepted.
		u, err := url.Parse(rawURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			logf("codingpolicy: invalid %s; kind %s disabled", env.url, env.kind)
			continue
		}
		token, ok := policyToken(env.tokenFile, env.token)
		if !ok {
			logf("codingpolicy: %s unreadable or directory; kind %s disabled", env.tokenFile, env.kind)
			continue
		}
		c.setEndpoint(env.kind, rawURL, token)
	}
	if len(c.endpoints) == 0 {
		return nil
	}
	return c
}

// policyToken reads one kind's token, from the file when fileEnv is set; false means the file failed.
func policyToken(fileEnv, valueEnv string) (string, bool) {
	tf := strings.TrimSpace(os.Getenv(fileEnv))
	if tf == "" {
		return strings.TrimSpace(os.Getenv(valueEnv)), true
	}
	// A directory or a missing file is a configuration error, never an empty token.
	fi, err := os.Stat(tf)
	if err != nil || fi.IsDir() {
		return "", false
	}
	b, err := os.ReadFile(tf)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}

// newCodingPolicyClient builds a client with the backend kind at baseURL; setEndpoint adds the others.
func newCodingPolicyClient(baseURL, token string, logf func(string, ...any)) *codingPolicyClient {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	c := &codingPolicyClient{
		// Filled by setEndpoint.
		endpoints: map[string]policyEndpoint{},
		httpCli: &http.Client{
			Timeout: codingPolicyTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		logf:  logf,
		now:   time.Now,
		cache: map[string]codingPolicyCacheItem{},
	}
	c.setEndpoint(policyKindBE, baseURL, token)
	return c
}

// prReviewLang returns the configured PR review language ("en" default, "id" for Bahasa Indonesia).
func prReviewLang() string {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GAOS_PR_REVIEW_LANG"))) {
	case "id", "id-id", "indonesian", "bahasa":
		return "id"
	default:
		return "en"
	}
}

// Fetch returns the active coding policy catalog for (kind, owner, repo), or nil
// when the integration is off, kind has no URL, or the catalog is TBD/empty. A fe or auto catalog
// with no valid docs base URL is nil: the evidence check needs a host to hold links to.
func (c *codingPolicyClient) Fetch(ctx context.Context, kind, owner, repo string) *codingPolicyCatalog {
	cat, _ := c.Catalog(ctx, kind, owner, repo)
	return cat
}

// Catalog is Fetch that tells "no catalog applies" (nil, nil) from "it could not be read and none is cached".
func (c *codingPolicyClient) Catalog(ctx context.Context, kind, owner, repo string) (*codingPolicyCatalog, error) {
	if !c.kindEnabled(kind) {
		return nil, nil
	}
	fullRepo := strings.TrimSpace(repo)
	if strings.TrimSpace(owner) != "" && fullRepo != "" {
		fullRepo = strings.TrimSpace(owner) + "/" + fullRepo
	}
	cacheKey := kind + "|" + strings.ToLower(fullRepo)
	now := c.now()

	c.mu.Lock()
	cached, hasCached := c.cache[cacheKey]
	c.mu.Unlock()
	if hasCached && now.Sub(cached.fetchedAt) < codingPolicyCacheTTL {
		return cached.cat, nil
	}

	cat, err := c.fetchHTTP(ctx, kind, fullRepo)
	if err != nil {
		c.logf("codingpolicy: fetch failed (%v)", err)
		if hasCached {
			return cached.cat, nil
		}
		return nil, err
	}
	cat = usablePolicyCatalog(cat, kind, c.logf)
	c.putCache(cacheKey, cat, now)
	return cat, nil
}

// usablePolicyCatalog prepares an answer of the catalog endpoint for the packet, or answers nil when it
// holds nothing to attach. The backtest reads a saved answer through it too (D-148).
func usablePolicyCatalog(cat *codingPolicyCatalog, kind string, logf func(string, ...any)) *codingPolicyCatalog {
	// D-143: the reviewer is told the kind GAOS asked for, never one the portal names instead.
	if got := strings.ToLower(strings.TrimSpace(cat.Stack)); got != "" && got != kind {
		logf("codingpolicy: asked for kind %s and got another; no policy is attached", kind)
		cat.Policies = nil
	}
	cat.Stack = kind
	screenPolicies(cat.Policies, logf)
	if strings.EqualFold(cat.Status, "tbd") || len(cat.Policies) == 0 || (kind != policyKindBE && safePolicyURL(cat.DocsBaseURL) == "") {
		return nil
	}
	return cat
}

func (c *codingPolicyClient) putCache(key string, cat *codingPolicyCatalog, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cache == nil {
		c.cache = map[string]codingPolicyCacheItem{}
	}
	if _, ok := c.cache[key]; !ok {
		c.order = append(c.order, key)
		if len(c.order) > codingPolicyCacheMax {
			delete(c.cache, c.order[0])
			c.order = c.order[1:]
		}
	}
	c.cache[key] = codingPolicyCacheItem{cat: cat, fetchedAt: at}
}

func (c *codingPolicyClient) fetchHTTP(ctx context.Context, kind, fullRepo string) (*codingPolicyCatalog, error) {
	// The URL and the token always come from the same kind.
	ep := c.endpoints[kind]
	u, err := url.Parse(ep.url)
	if err != nil {
		return nil, fmt.Errorf("invalid-url")
	}
	q := u.Query()
	q.Set("kind", kind)
	if fullRepo != "" {
		q.Set("repo", fullRepo)
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("request-build")
	}
	req.Header.Set("Accept", "application/json")
	if ep.token != "" {
		req.Header.Set("Authorization", "Bearer "+ep.token)
	}
	cli := c.httpCli
	if cli == nil {
		cli = &http.Client{
			Timeout: codingPolicyTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, fmt.Errorf("network-error")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("http-%d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, codingPolicyMaxHTTP+1))
	if err != nil {
		return nil, fmt.Errorf("read-error")
	}
	if len(raw) > codingPolicyMaxHTTP {
		return nil, fmt.Errorf("response-too-large")
	}
	var cat codingPolicyCatalog
	if err := json.Unmarshal(raw, &cat); err != nil {
		return nil, fmt.Errorf("invalid-json")
	}
	return &cat, nil
}

// sanitizePolicyText neutralizes triple-backtick fences so remote catalog prose
// cannot break out of Markdown blocks or spoof gaos-pr-review / gaos-handoff fences.
func sanitizePolicyText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "```", "~~~")
	return strings.TrimSpace(s)
}

// exampleSafeForEgress reports whether an illustrative code example triggers
// any egress secret detector. Examples that look like real secrets are omitted
// so they never cause a false-positive RuleSecret refusal.
func exampleSafeForEgress(ex string) bool {
	if strings.TrimSpace(ex) == "" {
		return false
	}
	return len(reportFindings(EgressPolicy{}, []PacketPart{{Path: codingPolicyPacketPath, Body: ex}})) == 0
}

// screenPolicies empties every catalog field an egress detector matches (D-143): one such field in the
// packet would refuse every review that attaches the catalog. A matched title becomes the policy's id.
// The log names the policy and the field, never the text.
func screenPolicies(ps []codingPolicyEntry, logf func(string, ...any)) {
	for i := range ps {
		p := &ps[i]
		for _, f := range []struct {
			name string
			text *string
			with string
		}{{"title", &p.Title, p.ID}, {"summary", &p.Summary, ""}, {"expected_fix", &p.ExpectedFix, ""}, {"detection_cue", &p.DetectionCue, ""}} {
			if strings.TrimSpace(*f.text) != "" && !exampleSafeForEgress(*f.text) {
				*f.text = f.with
				logf("codingpolicy: %.40q: its %s looks like a secret and is left out", p.ID, f.name)
			}
		}
		var scope []string
		for _, sc := range p.Scope {
			if strings.TrimSpace(sc) != "" && !exampleSafeForEgress(sc) {
				logf("codingpolicy: %.40q: its scope looks like a secret and is left out", p.ID)
				continue
			}
			scope = append(scope, sc)
		}
		p.Scope = scope
	}
}

// Detail tiers for renderCodingPolicyPart, richest first. The renderer picks the richest
// tier at which EVERY active policy still fits the byte cap: dropping a policy's examples
// costs the reviewer less than never hearing about the policy at all (a catalog that grew
// from 40 to 46 policies silently lost its last 12 under the old stop-at-the-cap rule).
const (
	policyTierFull      = iota // rule + expected fix + scope + detection cue + example
	policyTierNoExample        // rule + expected fix + scope + detection cue
	policyTierNoCue            // rule + expected fix + scope
	policyTierCompact          // shorter rule + expected fix (the floor D-143 raises entries to)
	policyTierRuleOnly         // shortest rule
	policyTierIDOnly           // id, title, severity, reference
)

const (
	policyTierLast          = policyTierIDOnly
	policyOmittedNoteBudget = 768 // bytes reserved for the omitted-IDs notice
	policyOmittedIDsShown   = 40
)

// The byte limits of an entry's fields. The rule is whole at the richer tiers: a rule cut in the middle
// loses its last clause, which is where the exceptions and the dependencies are (D-148).
const (
	policyRuleMax        = 700
	policyRuleCompactMax = 420
	policyRuleShortMax   = 200
	policyFixMax         = 360
	policyExampleMax     = 420
	policyScopeMax       = 120
	policyCueMax         = 240
)

// policyCut cuts a field at n bytes on a rune boundary and says so with a mark.
func policyCut(s string, n int, mark string) string {
	if len(s) <= n {
		return s
	}
	return capBytes(s, n) + mark
}

// policyLine is a field as one line of the entry.
func policyLine(s string) string { return strings.Join(strings.Fields(sanitizePolicyText(s)), " ") }

func renderCodingPolicyEntry(p codingPolicyEntry, tier int) string {
	var entry strings.Builder
	vsev := strings.ToLower(strings.TrimSpace(p.ViolationSeverity))
	if prSeverityRank(vsev) < 0 {
		vsev = "medium"
	}
	fmt.Fprintf(&entry, "## [%s] %s (violation_severity: %s)\n", sanitizePolicyText(p.ID), sanitizePolicyText(p.Title), vsev)
	if u := safePolicyURL(p.DocsURL); u != "" {
		fmt.Fprintf(&entry, "- Reference: %s\n", u)
	}
	if tier <= policyTierNoCue {
		var scope []string
		for _, sc := range p.Scope {
			if sc = policyLine(sc); sc != "" {
				scope = append(scope, sc)
			}
		}
		if len(scope) > 0 {
			fmt.Fprintf(&entry, "- Applies to: %s\n", policyCut(strings.Join(scope, ", "), policyScopeMax, "..."))
		}
	}
	if tier < policyTierIDOnly {
		ruleMax := policyRuleMax
		switch {
		case tier >= policyTierRuleOnly:
			ruleMax = policyRuleShortMax
		case tier == policyTierCompact:
			ruleMax = policyRuleCompactMax
		}
		if s := sanitizePolicyText(p.Summary); s != "" {
			fmt.Fprintf(&entry, "- Rule: %s\n", policyCut(s, ruleMax, "..."))
		}
	}
	if tier <= policyTierNoExample {
		if cue := policyLine(p.DetectionCue); cue != "" {
			fmt.Fprintf(&entry, "- Look for: %s\n", policyCut(cue, policyCueMax, "..."))
		}
	}
	if tier <= policyTierCompact {
		if fix := sanitizePolicyText(p.ExpectedFix); fix != "" {
			fmt.Fprintf(&entry, "- Expected Fix: %s\n", policyCut(fix, policyFixMax, "..."))
		}
	}
	if tier == policyTierFull {
		if ex := sanitizePolicyText(p.Examples); ex != "" && exampleSafeForEgress(ex) {
			fmt.Fprintf(&entry, "- Example:\n%s\n", policyCut(ex, policyExampleMax, "\n..."))
		}
	}
	entry.WriteString("\n")
	return entry.String()
}

// renderCodingPolicyPart formats a fetched coding policy catalog into a compact
// Markdown document capped at codingPolicyMaxBytes (48 KiB). Every active policy is
// kept by lowering the per-policy detail tier; only when even the id-only tier cannot
// hold them all are the tail policies cut, and their IDs are then listed explicitly. When the
// common tier is below NoExample, entries are raised one by one, in catalog order, while they fit
// (D-143): first every entry to rule plus expected fix, then to its scope, then to its detection cue
// (D-148), so a growing catalog loses the least useful detail of its last entries first.
func renderCodingPolicyPart(cat *codingPolicyCatalog) string {
	if cat == nil || len(cat.Policies) == 0 {
		return ""
	}
	var head strings.Builder
	head.WriteString(codingPolicyHeading + "\n\n")
	if st := strings.ToLower(strings.TrimSpace(cat.Stack)); st == policyKindBE || st == policyKindFE || st == policyKindAuto {
		fmt.Fprintf(&head, "Stack: %s\n\n", st)
	}
	head.WriteString("Use ONLY the Policy IDs (`[ID]`), violation severities, expected fixes, examples, and reference URLs listed below when citing coding policy violations.\n\n")
	if u := safePolicyURL(cat.DocsBaseURL); u != "" {
		fmt.Fprintf(&head, "Documentation base URL: %s\n\n", u)
	}
	var active []codingPolicyEntry
	for _, p := range cat.Policies {
		if p.active() {
			active = append(active, p)
		}
	}
	if len(active) == 0 {
		return ""
	}

	var out string
	for tier := policyTierFull; tier <= policyTierLast; tier++ {
		var b strings.Builder
		b.WriteString(head.String())
		var entries []string
		fit := 0
		limit := codingPolicyMaxBytes
		if tier == policyTierLast {
			limit -= policyOmittedNoteBudget // keep room for the omitted-IDs notice
		}
		for _, p := range active {
			entry := renderCodingPolicyEntry(p, tier)
			if b.Len()+len(entry) > limit {
				break
			}
			b.WriteString(entry)
			entries = append(entries, entry)
			fit++
		}
		out = b.String()
		if fit == len(active) {
			if tier <= policyTierNoExample {
				return out
			}
			size := len(out)
			for _, up := range []int{policyTierCompact, policyTierNoCue, policyTierNoExample} {
				if up >= tier {
					continue
				}
				for i, p := range active {
					richer := renderCodingPolicyEntry(p, up)
					if next := size - len(entries[i]) + len(richer); next <= codingPolicyMaxBytes {
						entries[i], size = richer, next
					}
				}
			}
			return head.String() + strings.Join(entries, "")
		}
		if tier == policyTierLast {
			if fit == 0 {
				return ""
			}
			// Still too many even at the leanest tier: say which ones were left out.
			omitted := active[fit:]
			shown := omitted
			if len(shown) > policyOmittedIDsShown {
				shown = shown[:policyOmittedIDsShown]
			}
			ids := make([]string, 0, len(shown))
			for _, p := range shown {
				ids = append(ids, sanitizePolicyText(p.ID))
			}
			note := fmt.Sprintf("> Catalog truncated at the size cap; %d policies not listed here: %s", len(omitted), strings.Join(ids, ", "))
			if len(omitted) > len(shown) {
				note += fmt.Sprintf(" (+%d more)", len(omitted)-len(shown))
			}
			return out + note + "\n"
		}
	}
	return out
}
