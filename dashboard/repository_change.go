package main

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

// What an agent changed in a repository card's checkout, and whether GAOS may send it (D-155, BR-81,
// docs/designs/repository-task-pr.md §3.3). The base is GitHub's file list of the pinned commit. The
// checkout's own .git is never asked: the agent could have written it.

const (
	changeMaxFiles = 50
	changeMaxFile  = 256 << 10
	changeMaxTotal = 1 << 20
	changeMaxOld   = 1 << 20
	changeMaxAsked = 200
	treeMaxEntries = 20000
	emptyBlobSHA   = "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391"
)

// The words of a change; the page shows them beside the sign.
const (
	changeNew     = "new"
	changeChanged = "changed"
	changeDeleted = "deleted"
)

// repoFileChange is one path that differs from the pinned commit.
type repoFileChange struct {
	Path, Kind, Mode, SHA string
	Text                  string // the new content; "" for a deleted or refused file
	Refused               string // why this file cannot be sent, "" when it can
	Hidden                bool   // the path itself looks like a secret: it is not shown
	size                  int64
}

// repositoryChange is the whole difference, with everything that forbids sending it.
type repositoryChange struct {
	Commit       string
	Files        []repoFileChange
	More         int    // changed files beyond those in Files
	Refused      string // why the change as a whole cannot be sent
	Ignored      []string
	IgnoredCount int
	Digest       string
	Default      string // the repository's default branch
	base         map[string]ghTreeNode
}

// Sendable reports that nothing was refused and something changed.
func (c repositoryChange) Sendable() bool {
	return len(c.Files) > 0 && c.Refused == "" && !slices.ContainsFunc(c.Files, func(f repoFileChange) bool { return f.Refused != "" })
}

// checkoutReader reads a card's checkout; the ai-manager adapter is one.
type checkoutReader interface {
	readCheckout(ctx context.Context, at checkoutPlace, paths []string, content bool) (checkoutListing, error)
}

var errTreeTooLarge = &repoPRError{"worker-unread", "The repository has too many files to compare."}

// prepareRepositoryChange compares the checkout with the pinned commit and applies every rule.
func prepareRepositoryChange(ctx context.Context, worker checkoutReader, gh *issuePRWriter, at checkoutPlace, repo, branch string) (repositoryChange, error) {
	c := repositoryChange{Commit: at.Commit}
	var listing checkoutListing
	var listErr, treeErr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); listing, listErr = worker.readCheckout(ctx, at, nil, false) }()
	c.base, treeErr = gh.tree(ctx, repo, at.Commit)
	wg.Wait()
	if listErr != nil {
		return c, listErr
	}
	if treeErr != nil {
		return c, treeErr
	}
	if err := c.compare(ctx, worker, at, listing); err != nil {
		return c, err
	}
	if len(c.Files) == 0 {
		return c, nil
	}
	var err error
	if c.Default, c.Refused, err = gh.mayPublish(ctx, repo, branch, c.base); err != nil {
		return c, err
	}
	if n := len(c.Files); n > changeMaxFiles {
		c.Refused = itoa(n) + " files changed. GAOS sends at most " + itoa(changeMaxFiles) + "."
		c.Files, c.More = c.Files[:changeMaxFiles], n-changeMaxFiles
		for i := range c.Files {
			c.Files[i].refusePath()
		}
		return c, nil
	}
	if err := c.readAndCheck(ctx, worker, gh, at, repo); err != nil {
		return c, err
	}
	c.Digest = c.digest()
	return c, nil
}

// compare fills Files with what is new, changed or deleted, in path order.
func (c *repositoryChange) compare(ctx context.Context, worker checkoutReader, at checkoutPlace, listing checkoutListing) error {
	if len(listing.Files) > treeMaxEntries {
		return errTreeTooLarge
	}
	seen := make(map[string]bool, len(listing.Files))
	add := func(f checkoutFile) {
		seen[f.Path] = true
		old, had := c.base[f.Path]
		switch {
		case !had:
			c.Files = append(c.Files, repoFileChange{Path: f.Path, Kind: changeNew, Mode: f.Mode, SHA: f.SHA, size: f.Size})
		case old.Mode != f.Mode || old.SHA != f.SHA:
			c.Files = append(c.Files, repoFileChange{Path: f.Path, Kind: changeChanged, Mode: f.Mode, SHA: f.SHA, size: f.Size})
		}
	}
	for _, f := range listing.Files {
		add(f)
	}
	// A path the list lacks is deleted, or tracked although an ignore rule names it.
	var ask []string
	for p := range c.base {
		if !seen[p] {
			ask = append(ask, p)
		}
	}
	if len(ask) > changeMaxAsked {
		return errTreeTooLarge
	}
	if len(ask) > 0 {
		sort.Strings(ask)
		got, err := worker.readCheckout(ctx, at, ask, false)
		if err != nil {
			return err
		}
		if len(got.Files) != len(ask) {
			return workerUnread("The worker's answer could not be read.")
		}
		for i, f := range got.Files {
			switch {
			case f.Path != ask[i]:
				return workerUnread("The worker's answer could not be read.")
			case !f.Missing:
				add(f)
			case c.base[f.Path].Mode != modeSubmodule: // an empty submodule folder is no change
				c.Files = append(c.Files, repoFileChange{Path: f.Path, Kind: changeDeleted})
			}
		}
	}
	sort.Slice(c.Files, func(i, j int) bool { return c.Files[i].Path < c.Files[j].Path })
	for i := 1; i < len(c.Files); i++ {
		if c.Files[i].Path == c.Files[i-1].Path {
			return workerUnread("The worker's answer could not be read.")
		}
	}
	// What git would not commit: an ignored path that the pinned commit does not hold.
	c.IgnoredCount = listing.IgnoredCount
	for _, p := range listing.Ignored {
		if _, tracked := c.base[strings.TrimSuffix(p, "/")]; tracked {
			c.IgnoredCount--
			continue
		}
		c.Ignored = append(c.Ignored, p)
	}
	return nil
}

// refusePath applies the rules that need only the path and the mode.
func (f *repoFileChange) refusePath() {
	f.Refused, f.Hidden = refusedPath(f.Path)
	if f.Refused == "" && f.Kind != changeDeleted && f.Mode != "100644" && f.Mode != "100755" {
		f.Refused = "It is not a plain file: links, submodules and special files are not sent."
	}
	if f.Refused == "" && f.Kind != changeDeleted && f.size > changeMaxFile {
		f.Refused = "It is larger than 256 KiB."
	}
}

func (c *repositoryChange) readAndCheck(ctx context.Context, worker checkoutReader, gh *issuePRWriter, at checkoutPlace, repo string) error {
	var total int64
	var paths []string
	var at2 []int // the index in Files of each path
	for i := range c.Files {
		f := &c.Files[i]
		f.refusePath()
		if f.Refused == "" && f.Kind != changeDeleted {
			total += f.size
			paths, at2 = append(paths, f.Path), append(at2, i)
		}
	}
	if total > changeMaxTotal {
		if c.Refused == "" {
			c.Refused = "The changed files are larger than 1 MiB together."
		}
		return nil
	}
	if len(paths) == 0 {
		return nil
	}
	got, err := worker.readCheckout(ctx, at, paths, true)
	if err != nil {
		return err
	}
	if len(got.Files) != len(paths) {
		return workerUnread("The worker's answer could not be read.")
	}
	texts := make([][]byte, len(paths))
	for i, f := range got.Files {
		want := c.Files[at2[i]]
		if f.Path != want.Path || f.Mode != want.Mode || gitBlobSHA(f.Content) != want.SHA {
			return workerUnread("The files changed while they were read. Read them again.")
		}
		texts[i] = f.Content
	}
	errs := make([]error, len(paths))
	slots := make(chan struct{}, 5)
	var wg sync.WaitGroup
	for i := range paths {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			errs[i] = c.checkText(ctx, gh, repo, &c.Files[at2[i]], texts[i])
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// checkText applies the rules on a file's added lines, against its version at the pinned commit.
func (c *repositoryChange) checkText(ctx context.Context, gh *issuePRWriter, repo string, f *repoFileChange, text []byte) error {
	if !utf8.Valid(text) {
		f.Refused = "It is not a UTF-8 text file, so it cannot be checked."
		return nil
	}
	var old string
	if was, had := c.base[f.Path]; had && was.Type == "blob" && was.Mode != modeSymlinkGit {
		if was.Size > changeMaxOld {
			f.Refused = "Its earlier version is too large to check."
			return nil
		}
		b, err := gh.blob(ctx, repo, was.SHA)
		if err != nil {
			return err
		}
		old = string(b)
	}
	lines := fixLines(string(text))
	for _, n := range addedLines(fixLines(old), lines) {
		switch l := lines[n]; {
		case looksSecret(f.Path, l):
			f.Refused = "Line " + itoa(n+1) + " looks like a password, key or token."
			return nil
		case hasBidi(l) || strings.ContainsFunc(l, isInvisibleTag):
			f.Refused = "Line " + itoa(n+1) + " holds invisible characters."
			return nil
		}
	}
	f.Text = string(text)
	return nil
}

// digest names exactly this change: what the operator saw is what the click sends.
func (c *repositoryChange) digest() string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n", c.Commit)
	for _, f := range c.Files {
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\n", f.Kind, f.Path, f.Mode, f.SHA)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func gitBlobSHA(b []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(b))
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}

// addedLines are the indexes of the new lines the old text does not have: changedLines, with places.
func addedLines(oldL, newL []string) []int {
	have := map[string]int{}
	for _, l := range oldL {
		have[l]++
	}
	var out []int
	for i, l := range newL {
		if have[l] > 0 {
			have[l]--
			continue
		}
		out = append(out, i)
	}
	return out
}

// ---------------------------------------------------------------- the path rules

// Each entry is a lower-case glob of one path segment; "x/" names a folder and all below it. All
// apply in any folder and letter case.
var (
	ciNames = []string{".gitlab-ci.yml", ".gitlab/", "jenkinsfile*", ".circleci/", "azure-pipelines*.yml", "azure-pipelines*.yaml",
		"bitbucket-pipelines.yml", ".drone.yml", ".travis.yml", ".buildkite/", ".woodpecker*", ".woodpecker/", "appveyor.yml", "cloudbuild.y*ml"}
	ownerNames = []string{".github/", "codeowners"}
	aiNames    = []string{"claude.md", "claude.local.md", "agents.md", "gemini.md", ".claude/", ".mcp.json", ".cursor/", ".cursorrules",
		".windsurfrules", ".gemini/", ".codex/", ".agents/", ".clinerules", ".clinerules/", ".roo/"}
	machineNames = []string{".gitattributes", ".vscode/", ".devcontainer/", ".husky/", ".githooks/", ".idea/", ".envrc",
		".pre-commit-config.yaml", ".gitmodules"}
)

func namedBy(names []string, p string) bool {
	segs := strings.Split(strings.ToLower(p), "/")
	for i, seg := range segs {
		for _, name := range names {
			glob, folder := strings.CutSuffix(name, "/")
			if folder == (i == len(segs)-1) {
				continue // a folder rule needs something below it, a file rule the last segment
			}
			if ok, _ := path.Match(glob, seg); ok {
				return true
			}
		}
	}
	return false
}

// refusedPath is why a path may not be sent. hide says that the path itself looks like a secret.
func refusedPath(p string) (why string, hide bool) {
	for _, d := range detectors {
		if d.re.MatchString(p) {
			return "Its name looks like a password, key or token.", true
		}
	}
	switch {
	case !fixPathOK(p):
		return "Its name holds characters GAOS does not send.", false
	case namedBy(ciNames, p), namedBy(ownerNames, p):
		return "It decides what CI runs or who must review.", false
	case namedBy(aiNames, p):
		return "It gives instructions to AI tools.", false
	case namedBy(machineNames, p):
		return "It can run or hide things on a developer's machine or in a review.", false
	case isEnvFile(strings.ToLower(p)):
		return "Its name says that it holds secrets.", false
	}
	return "", false
}

// isCIFile reports a file that makes a forge or a CI server run something on a push.
func isCIFile(p string) bool {
	low := strings.ToLower(p)
	yaml := strings.HasSuffix(low, ".yml") || strings.HasSuffix(low, ".yaml")
	if yaml && (strings.HasPrefix(low, ".github/workflows/") || strings.HasPrefix(low, ".github/actions/")) {
		return true
	}
	return namedBy(ciNames, p)
}

// ---------------------------------------------------------------- the secret rule

// screenBody was made for prose and fires on code such as `token = getToken()`. For code a name must
// be given a quoted text. What this misses on purpose is in the design, §3.3.
var (
	quotedSecret = regexp.MustCompile("(?i)(?:secret|token|api_?key|private_?key|access_?key)[A-Za-z0-9_]*[\"'`]?\\s*(?::=|=|:)\\s*(?:\"[^\"\\s]{12,}\"|'[^'\\s]{12,}'|`[^`\\s]{12,}`)")
	quotedPass   = regexp.MustCompile("(?i)(?:password|passwd)[A-Za-z0-9_]*[\"'`]?\\s*(?::=|=|:)\\s*(?:\"[^\"]{8,}\"|'[^']{8,}'|`[^`]{8,}`)")
	xmlSecret    = regexp.MustCompile(`(?i)<[^<>/]*(?:password|passwd|secret|token|api_?key|private_?key|access_?key)[^<>]*>[^<>\s]{6,}</`)
	configExt    = []string{".yml", ".yaml", ".properties", ".ini", ".toml", ".conf", ".cfg", ".sh", ".tf", ".tfvars", ".gradle", ""}
)

func looksSecret(file, line string) bool {
	for _, d := range detectors {
		if d.name != "env-assignment" && d.re.MatchString(line) {
			return true
		}
	}
	if quotedSecret.MatchString(line) || quotedPass.MatchString(line) || xmlSecret.MatchString(line) {
		return true
	}
	return slices.Contains(configExt, strings.ToLower(path.Ext(file))) && screenBody(line)
}

// isInvisibleTag adds to hasBidi the invisible operators and the Unicode tag characters.
func isInvisibleTag(r rune) bool { return r >= 0x2061 && r <= 0x2064 || r >= 0xE0000 && r <= 0xE007F }
