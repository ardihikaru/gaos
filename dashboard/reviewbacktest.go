package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// The reviewer's backtest (D-148, docs/designs/pr-review-inline.md §6): `dashboard review-backtest`
// writes the prompt the production reviewer would get for a saved pull request, and scores the replies
// a person saved beside it. It opens no network connection and no store, so it can neither post a
// review nor spend a model turn: the operator runs the turns outside GAOS (BR-56, BR-77).

// backtestExpect is one line of a case's answer key: this policy, on this path, at one of these lines.
type backtestExpect struct {
	Policy string `json:"policy"`
	Path   string `json:"path"`
	Lines  []int  `json:"lines"`
}

// backtestGap is a problem no policy covers: this path, at one of these lines.
type backtestGap struct {
	Path  string `json:"path"`
	Lines []int  `json:"lines"`
}

// backtestCase is one saved pull request. Expect and Forbid are the answer key and never enter the prompt.
type backtestCase struct {
	Title  string           `json:"title"`
	Body   string           `json:"body"`
	Author string           `json:"author"`
	Role   string           `json:"role"`
	Kind   string           `json:"kind"`
	Lang   string           `json:"lang"`
	Head   string           `json:"head"`
	Files  []ghFile         `json:"files"`
	Expect []backtestExpect `json:"expect"`
	Forbid []string         `json:"forbid"`
	// ExpectGaps are places where a serious problem no policy covers must be found (D-152); MaxGaps is the most
	// such findings a reply may hold, absent for no limit.
	ExpectGaps []backtestGap `json:"expectGaps"`
	MaxGaps    *int          `json:"maxGaps"`

	name string
}

// backtestReply is what one reply earned.
type backtestReply struct {
	File      string   `json:"file"`
	Invalid   string   `json:"invalid,omitempty"`
	Missed    []string `json:"missed,omitempty"`
	Forbidden []string `json:"forbidden,omitempty"`
	Findings  int      `json:"findings"`
	OnLine    int      `json:"on_line"`
	Other     []string `json:"other,omitempty"` // findings outside the key; a person judges them
	// Gaps are the findings no policy covers that GAOS would keep as policy proposals, Dropped the lesser ones it
	// would only count; a person checks that no listed policy covers them (D-152).
	Gaps    []string `json:"gaps,omitempty"`
	Dropped int      `json:"dropped,omitempty"`
	GapErr  string   `json:"gap_error,omitempty"`
}

func (r backtestReply) wrong() bool { return len(r.Missed)+len(r.Forbidden) > 0 || r.GapErr != "" }

type backtestResult struct {
	Name    string          `json:"name"`
	Error   string          `json:"error,omitempty"`
	Replies []backtestReply `json:"replies"`
}

var backtestNameRe = regexp.MustCompile(`^[a-z0-9-]{1,60}$`)

const backtestMaxInvalidPct = 10

// runReviewBacktest answers the exit code: 0 the gate holds, 1 it does not, 2 a case has no reply yet or
// the input is bad.
func runReviewBacktest(args []string, out, errw io.Writer) int {
	fs := flag.NewFlagSet("review-backtest", flag.ContinueOnError)
	fs.SetOutput(errw)
	casesDir := fs.String("cases", "", "directory of <name>.json cases")
	catalogs := fs.String("catalog", "", "saved catalog answers: be=FILE[,fe=FILE,auto=FILE]")
	outDir := fs.String("out", "", "directory for the prompts and the replies")
	if fs.Parse(args) != nil {
		return 2
	}
	fail := func(err error) int { fmt.Fprintln(errw, "review-backtest:", err); return 2 }
	if *casesDir == "" || *catalogs == "" || *outDir == "" || fs.NArg() > 0 {
		return fail(errors.New("-cases, -catalog and -out are required"))
	}
	cdir, err := outsideWorkTree(*casesDir)
	if err != nil {
		return fail(err)
	}
	odir, err := outsideWorkTree(*outDir)
	if err != nil {
		return fail(err)
	}
	cats, err := loadBacktestCatalogs(*catalogs)
	if err != nil {
		return fail(err)
	}
	cases, err := loadBacktestCases(cdir)
	if err != nil {
		return fail(err)
	}
	prompts := make([]string, len(cases))
	results := make([]backtestResult, len(cases))
	sum := sha256.New()
	for i, c := range cases {
		results[i].Name = c.name
		if prompts[i], err = backtestPrompt(c, cats); err != nil {
			results[i].Error = err.Error()
		}
		fmt.Fprintf(sum, "%s\x00%s\x00", c.name, prompts[i])
	}
	dir := filepath.Join(odir, hex.EncodeToString(sum.Sum(nil))[:12])
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fail(err)
	}
	for i, c := range cases {
		if prompts[i] == "" {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, c.name+".prompt.md"), []byte(prompts[i]), 0o600); err != nil {
			return fail(err)
		}
		files, _ := filepath.Glob(filepath.Join(dir, c.name+".*.reply.md"))
		sort.Strings(files)
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				return fail(err)
			}
			r := scoreBacktestReply(c, string(b), cats[c.Kind])
			r.File = filepath.Base(f)
			results[i].Replies = append(results[i].Replies, r)
		}
	}
	code := backtestVerdict(results)
	raw, _ := json.MarshalIndent(results, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "summary.json"), append(raw, '\n'), 0o600); err != nil {
		return fail(err)
	}
	printBacktest(out, dir, results, code)
	return code
}

// outsideWorkTree resolves a directory, which may not exist yet, and refuses one inside a git work tree:
// a case holds a private repository's code, and GAOS's own repository is public (D-085).
func outsideWorkTree(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	base, rest := abs, ""
	for {
		real, err := filepath.EvalSymlinks(base)
		if err == nil {
			abs = filepath.Join(real, rest)
			break
		}
		if _, lerr := os.Lstat(base); lerr == nil {
			return "", fmt.Errorf("%s cannot be resolved", dir) // a dangling link could lead anywhere
		}
		parent := filepath.Dir(base)
		if parent == base {
			return "", err
		}
		base, rest = parent, filepath.Join(filepath.Base(base), rest)
	}
	for d := abs; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return "", fmt.Errorf("%s is inside a git work tree; keep cases and replies outside any repository", dir)
		}
		if d == filepath.Dir(d) {
			return abs, nil
		}
	}
}

func loadBacktestCatalogs(spec string) (map[string]*codingPolicyCatalog, error) {
	out := map[string]*codingPolicyCatalog{}
	for _, part := range strings.Split(spec, ",") {
		kind, file, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok || (kind != policyKindBE && kind != policyKindFE && kind != policyKindAuto) {
			return nil, fmt.Errorf("-catalog: %q is not be=FILE, fe=FILE or auto=FILE", part)
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		var cat codingPolicyCatalog
		if err := json.Unmarshal(b, &cat); err != nil {
			return nil, fmt.Errorf("the %s catalog is not valid JSON", kind)
		}
		usable := usablePolicyCatalog(&cat, kind, func(string, ...any) {})
		if usable == nil {
			return nil, fmt.Errorf("the %s catalog holds no policy to attach", kind)
		}
		out[kind] = usable
	}
	return out, nil
}

func loadBacktestCases(dir string) ([]backtestCase, error) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(files) == 0 {
		return nil, errors.New("no <name>.json case in the cases directory")
	}
	sort.Strings(files)
	var out []backtestCase
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		if !backtestNameRe.MatchString(name) {
			return nil, fmt.Errorf("case name %q: use a-z, 0-9 and -, at most 60", name)
		}
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		c := backtestCase{name: name}
		if err := json.Unmarshal(b, &c); err != nil {
			return nil, fmt.Errorf("case %s is not valid JSON", name)
		}
		if !isPRReviewerRole(c.Role) {
			return nil, fmt.Errorf("case %s: role %q is not a reviewer role", name, c.Role)
		}
		out = append(out, c)
	}
	return out, nil
}

// backtestPrompt is the production prompt of one case, without the product's Blueprint.
func backtestPrompt(c backtestCase, cats map[string]*codingPolicyCatalog) (string, error) {
	files, hidden, added := hideInFiles(c.Files)
	title, inTitle := hideInText(c.Title)
	body, inBody := hideInText(c.Body)
	pc := prContext{Title: title, Body: body, Author: c.Author, Diff: renderDiff(files), HeadSHA: c.Head,
		Hidden: hidden + inTitle + inBody, HiddenAdded: added}
	if c.Kind != "" {
		cat := cats[c.Kind]
		if cat == nil {
			return "", fmt.Errorf("no %s catalog was given", c.Kind)
		}
		pc.CodingPolicyMD, pc.PolicyRequired = renderCodingPolicyPart(cat), true
		pc.PolicyDocsBase = safePolicyURL(cat.DocsBaseURL)
	}
	key := "backtest/case#1:" + prJobReviewer
	cache := &prContextCache{}
	cache.put(key, pc)
	id := "BACKTEST-" + c.name
	pk := Packet{TaskID: id, RunID: id + "-1", Role: c.Role, Kind: TaskKindImplement,
		Parts: prPacketParts(cache, TaskRecord{ID: id, DedupKey: key, Role: c.Role})}
	cl, v, err := Screen(EgressPolicy{}, Target{}, pk)
	if err != nil {
		return "", fmt.Errorf("the egress pass refused the packet (%s)", v.Rule)
	}
	old, had := os.LookupEnv("GAOS_PR_REVIEW_LANG")
	defer func() {
		if had {
			_ = os.Setenv("GAOS_PR_REVIEW_LANG", old)
		} else {
			_ = os.Unsetenv("GAOS_PR_REVIEW_LANG")
		}
	}()
	_ = os.Setenv("GAOS_PR_REVIEW_LANG", c.Lang)
	return RenderPrompt(cl), nil
}

// scoreBacktestReply reads a reply as production does and holds it to the case's answer key.
func scoreBacktestReply(c backtestCase, reply string, cat *codingPolicyCatalog) backtestReply {
	rv, err := parsePRReview(reply)
	if err != nil {
		return backtestReply{Invalid: err.Error()}
	}
	var out backtestReply
	known := catalogIDs(cat)
	_, items := reviewItems(rv.Body)
	for _, it := range items { // the whole reply: a forbidden id is wrong even when it would not be posted
		if id := findingCitation(it, known); slices.Contains(c.Forbid, id) {
			path, line, _, _ := itemAnchor(it[0])
			out.Forbidden = append(out.Forbidden, fmt.Sprintf("%s at %s:%d", id, path, line))
		}
	}
	if cat != nil {
		sorted := sortReview(prReview{Severity: rv.Severity, Body: stripMarkers(rv.Body)}, known, c.Lang)
		rv, out.Dropped = sorted.Kept, sorted.Dropped
		out.GapErr = scoreBacktestGaps(c, sorted)
		for _, g := range sorted.Gaps {
			out.Gaps = append(out.Gaps, fmt.Sprintf("%s:%d (%s) %s", g.Path, g.Line, g.Severity, g.Title))
		}
		if rv.Severity != "none" {
			if err := validatePolicyFindings(rv.Body, safePolicyURL(cat.DocsBaseURL), known); err != nil {
				return backtestReply{Invalid: err.Error()}
			}
		}
		_, items = reviewItems(rv.Body)
	}
	if rv, _, err = fitReview(rv); err != nil {
		return backtestReply{Invalid: err.Error()}
	}
	_, items = reviewItems(rv.Body)
	_, comments := splitReview(rv.Body, diffLines(c.Files), "en")
	out.Findings, out.OnLine = len(items), len(comments)
	met := make([]bool, len(c.Expect))
	for _, it := range items {
		id := findingCitation(it, known)
		path, line, _, _ := itemAnchor(it[0])
		hit := false
		for i, e := range c.Expect {
			if e.Policy == id && e.Path == path && slices.Contains(e.Lines, line) {
				met[i], hit = true, true
			}
		}
		if !hit && !slices.Contains(c.Forbid, id) {
			out.Other = append(out.Other, fmt.Sprintf("%s at %s:%d", id, path, line))
		}
	}
	for i, e := range c.Expect {
		if !met[i] {
			out.Missed = append(out.Missed, fmt.Sprintf("%s at %s:%v", e.Policy, e.Path, e.Lines))
		}
	}
	return out
}

// scoreBacktestGaps holds the findings no policy covers to the case's key; "" when they meet it.
func scoreBacktestGaps(c backtestCase, sorted sortedReview) string {
	if sorted.Injection {
		return "the reply reports an attempt to instruct the reviewer"
	}
	for _, e := range c.ExpectGaps {
		if !slices.ContainsFunc(sorted.Gaps, func(g policyGap) bool { return g.Path == e.Path && slices.Contains(e.Lines, g.Line) }) {
			return fmt.Sprintf("no gap at %s:%v", e.Path, e.Lines)
		}
	}
	if c.MaxGaps != nil && len(sorted.Gaps) > *c.MaxGaps {
		return fmt.Sprintf("%d gaps, at most %d", len(sorted.Gaps), *c.MaxGaps)
	}
	return ""
}

// backtestVerdict is the exit code of a run (§6). A case none of whose replies is valid fails, however
// few invalid replies the whole run has.
func backtestVerdict(rs []backtestResult) int {
	total, invalid, wrong := 0, 0, false
	for _, r := range rs {
		if r.Error != "" || len(r.Replies) == 0 {
			return 2
		}
		bad := 0
		for _, p := range r.Replies {
			total++
			if p.Invalid != "" {
				bad++
			}
			wrong = wrong || p.wrong()
		}
		invalid += bad
		wrong = wrong || bad == len(r.Replies)
	}
	if wrong || invalid*100 > total*backtestMaxInvalidPct {
		return 1
	}
	return 0
}

func printBacktest(w io.Writer, dir string, rs []backtestResult, code int) {
	fmt.Fprintf(w, "prompts and replies: %s\n(the product's Blueprint is not in these prompts)\n\n", dir)
	for _, r := range rs {
		if r.Error != "" {
			fmt.Fprintf(w, "%-40s ERROR %s\n", r.Name, r.Error)
			continue
		}
		if len(r.Replies) == 0 {
			fmt.Fprintf(w, "%-40s no reply yet (%s.<n>.reply.md)\n", r.Name, r.Name)
			continue
		}
		for _, p := range r.Replies {
			verdict := "pass"
			switch {
			case p.Invalid != "":
				verdict = "INVALID " + p.Invalid
			case p.wrong():
				verdict = strings.TrimSuffix(fmt.Sprintf("FAIL missed %v, forbidden %v; %s", p.Missed, p.Forbidden, p.GapErr), "; ")
			}
			fmt.Fprintf(w, "%-40s %s; %d finding(s), %d on a line, other %v\n", p.File, verdict, p.Findings, p.OnLine, p.Other)
			for _, g := range p.Gaps {
				fmt.Fprintf(w, "    proposal: %s\n", g)
			}
			if p.Dropped > 0 {
				fmt.Fprintf(w, "    dropped: %d finding(s) no policy covers\n", p.Dropped)
			}
		}
	}
	fmt.Fprintf(w, "\n%s\n", map[int]string{0: "PASS", 1: "FAIL", 2: "INCOMPLETE"}[code])
}
