package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The size of a pull request (D-168, BR-84, docs/designs/pr-size-labels.md): a big or a huge one is labelled, and
// a huge one gets no AI review by itself. The measured size decides, never the label.

const (
	prNormal = "normal"
	prBig    = "big"
	prHuge   = "huge"

	// The most a normal and a big pull request may change.
	prNormalLines, prNormalFiles = 400, 15
	prBigLines, prBigFiles       = 1000, 30

	// skippedHuge is Result.Skipped's word when a huge pull request gets no reviewer card.
	skippedHuge = "huge-pull-request"

	resizeDeadline = time.Minute
)

// prSize is one measurement. Of names what was measured, "" when nothing was.
type prSize struct {
	Class        string
	Lines, Files int
	Of           string
}

func (z prSize) huge() bool { return z.Class == prHuge }

// sizeMark is the head and the base a size was measured at.
func sizeMark(head, base string) string { return head + " " + base }

func sizeClass(lines, files int) string {
	switch {
	case lines > prBigLines || files > prBigFiles:
		return prHuge
	case lines > prNormalLines || files > prNormalFiles:
		return prBig
	}
	return prNormal
}

// sizeOf measures a listing. Files the forge did not list count as files.
func sizeOf(files []ghFile, pr ghPR) prSize {
	z := prSize{Files: max(0, pr.ChangedFiles-len(files)), Of: sizeMark(pr.Head.SHA, pr.Base.Ref)}
	for _, f := range files {
		if countsForSize(f) {
			z.Files++
			z.Lines += f.Additions + f.Deletions
		}
	}
	z.Class = sizeClass(z.Lines, z.Files)
	return z
}

var lockfiles = map[string]bool{
	"go.sum": true, "go.work.sum": true, "package-lock.json": true, "npm-shrinkwrap.json": true, "yarn.lock": true,
	"pnpm-lock.yaml": true, "bun.lock": true, "bun.lockb": true, "composer.lock": true, "gemfile.lock": true,
	"poetry.lock": true, "pipfile.lock": true, "uv.lock": true, "cargo.lock": true, "pubspec.lock": true,
	"podfile.lock": true, "packages.lock.json": true, "gradle.lockfile": true,
}

var generatedSuffixes = []string{".pb.go", ".pb.gw.go", "_gen.go", ".gen.go", "_generated.go", ".generated.go",
	".generated.ts", ".min.js", ".min.css", ".js.map", ".css.map", ".snap"}

var (
	versionedSQLRe    = regexp.MustCompile(`^v\d+(_\d+)*__.*\.sql$`)
	generatedMarkerRe = regexp.MustCompile(`^[ +]// Code generated .* DO NOT EDIT\.$`)
	topHunkRe         = regexp.MustCompile(`^@@ -[01](?:,\d+)? \+1(?:,\d+)? @@`)
)

// countsForSize reports whether a changed file counts: not vendored code, a lockfile, generated code or a pure
// rename, and always a database migration.
func countsForSize(f ghFile) bool {
	p := strings.ToLower(f.Filename)
	base := path.Base(p)
	dirs := strings.Split(p, "/")
	dirs = dirs[:len(dirs)-1]
	migration, generated := false, false
	for i, d := range dirs {
		switch d {
		case "node_modules", "third_party":
			return false
		case "vendor": // deeper in the tree it may be the product's own code about vendors
			if i == 0 || (i+1 < len(dirs) && strings.Contains(dirs[i+1], ".")) {
				return false
			}
		case "migration", "migrations", "migrate":
			migration = true
		case "generated", "__generated__":
			generated = true
		}
	}
	if migration || strings.HasSuffix(base, ".up.sql") || strings.HasSuffix(base, ".down.sql") || versionedSQLRe.MatchString(base) {
		return true
	}
	if generated || lockfiles[base] || strings.HasPrefix(base, "zz_generated") ||
		(f.Status == "renamed" && f.Additions+f.Deletions == 0) {
		return false
	}
	for _, s := range generatedSuffixes {
		if strings.HasSuffix(base, s) {
			return false
		}
	}
	return !markedGenerated(f.Patch)
}

// markedGenerated reports Go's own marker near the top of a file.
func markedGenerated(patch string) bool {
	if !topHunkRe.MatchString(patch) {
		return false
	}
	for i, l := range strings.SplitN(patch, "\n", 22) {
		if i > 20 {
			break
		}
		if generatedMarkerRe.MatchString(strings.TrimSuffix(l, "\r")) {
			return true
		}
	}
	return false
}

// listingMayPass reports whether a failed listing may succeed when it is read again. An answer that was cut, and
// so is no JSON, will not.
func listingMayPass(err error) bool {
	var ge *ghError
	if errors.As(err, &ge) && ge.Limited {
		return true
	}
	var syn *json.SyntaxError
	var typ *json.UnmarshalTypeError
	return !errors.As(err, &syn) && !errors.As(err, &typ) && lookupTransient(err)
}

// sizeByTotals is the size without a listing: it leaves nothing out.
func sizeByTotals(pr ghPR) prSize {
	z := prSize{Lines: pr.Additions + pr.Deletions, Files: pr.ChangedFiles, Of: sizeMark(pr.Head.SHA, pr.Base.Ref)}
	z.Class = sizeClass(z.Lines, z.Files)
	return z
}

// sizeProvisional is the mark of a size taken by the totals because the listing failed for a moment. It matches no
// head, so the next poll measures again.
const sizeProvisional = "provisional"

// measure is the size of a pull request that was just read. A listing the forge will not give is replaced by the
// pull request's own totals, which leave nothing out; an error is one to try again.
func (f *prFlow) measure(ctx context.Context, owner, repo string, n int, pr ghPR) (prSize, error) {
	files, err := f.gh.pullFiles(ctx, owner, repo, n)
	switch {
	case err == nil:
		return sizeOf(files, pr), nil
	case listingMayPass(err):
		return prSize{}, err
	}
	z := sizeByTotals(pr)
	f.logf("prflow: size of %s measured by its totals: %s", aiPRRef(owner+"/"+repo, n), ghErrorClass(err))
	return z, nil
}

// labelSize puts the size label of a pull request's row right. have are the labels the forge just named.
func (f *prFlow) labelSize(ctx context.Context, productID, owner, repo string, n int, have []string) {
	if f.labels == nil {
		return
	}
	rows, _ := f.st.PullRequests(ctx, productID)
	if row, ok := reviewRow(rows, owner, repo, n); ok {
		f.labels.size(ctx, row, have)
	}
}

// resize follows an open pull request the poll just read: its size, its label, and the review that was skipped
// while it was huge. A row that was never measured is from before D-168 and stays as it is.
func (f *prFlow) resize(ctx context.Context, m Master, row PullRequest, gs ghPRState) {
	owner, repo, ok := ghOwnerRepo(row.Repo)
	if f == nil || !ok || row.SizeOf == "" || row.Kind != PRKindReview || row.State != PRStateOpen || !forgeHas(f.gh, row.Repo) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, resizeDeadline)
	defer cancel()
	if row.SizeOf != sizeMark(gs.HeadSHA, gs.Base) {
		pr := ghPR{ChangedFiles: gs.ChangedFiles, Additions: gs.Additions, Deletions: gs.Deletions}
		pr.Head.SHA, pr.Base.Ref = gs.HeadSHA, gs.Base
		z, err := f.measure(ctx, owner, repo, row.Number, pr)
		if err != nil {
			f.logf("prflow: size of %s not read: %s", aiPRRef(row.Repo, row.Number), ghErrorClass(err))
			return
		}
		if _, err := f.st.SetPRSize(ctx, m.ID, row.Key, z); err != nil {
			f.logf("prflow: size of %s not recorded: %s", aiPRRef(row.Repo, row.Number), errClass(err))
			return
		}
		if z.Class != row.SizeClass {
			f.logf("prflow: %s is now %s, was %s", aiPRRef(row.Repo, row.Number), z.Class, row.SizeClass)
		}
		row.setSize(z)
	}
	f.labels.size(ctx, row, gs.Labels)
	if row.SizeSkipped && row.SizeClass != prHuge && f.st.AIFlag().Load() {
		f.handle(ctx, PREvent{Kind: "github", Type: prTypeOpened, Org: owner, Repo: repo, PRNumber: row.Number, Title: gs.Title})
	}
}

// ---------------------------------------------------------------- the labels

// sizeLabels is the label of each class; a normal pull request has none.
var sizeLabels = map[string]string{prBig: LabelBigPR, prHuge: LabelHugePR}

func isSizeLabel(name string) bool { return name == LabelBigPR || name == LabelHugePR }

// removeSizeLabel takes one of the two size labels off a pull request. Any other name is refused before a request is
// made (BR-83). A label that is not there is as good as removed.
func (c *ghClient) removeSizeLabel(ctx context.Context, owner, repo string, n int, name string) error {
	if !isSizeLabel(name) {
		return fmt.Errorf("refused to remove label %q", name)
	}
	_, err := c.do(ctx, http.MethodDelete, c.base+"/repos/"+escPath(owner+"/"+repo)+"/issues/"+strconv.Itoa(n)+"/labels/"+escPath(name), nil)
	var ge *ghError
	if errors.As(err, &ge) && ge.Status == http.StatusNotFound {
		return nil
	}
	return err
}

func (f *forges) removeSizeLabel(ctx context.Context, owner, repo string, n int, name string) error {
	c, err := f.rc(owner, repo)
	if err != nil {
		return err
	}
	return c.removeSizeLabel(ctx, owner, repo, n, name)
}

// size makes the size label of a measured pull request say its size, whatever a person did to it.
func (l *aiLabeler) size(ctx context.Context, r PullRequest, have []string) {
	owner, repo, ok := ghOwnerRepo(r.Repo)
	if l == nil || !ok || r.SizeOf == "" {
		return
	}
	want := sizeLabels[r.SizeClass]
	for _, name := range []string{LabelBigPR, LabelHugePR} {
		if name != want && containsFold(have, name) {
			l.write(ctx, owner, repo, func(ctx context.Context) error { return l.gh.removeSizeLabel(ctx, owner, repo, r.Number, name) })
		}
	}
	if want != "" && !containsFold(have, want) {
		l.add(ctx, r.ProductID, owner, repo, r.Number, want)
	}
}

// ---------------------------------------------------------------- the row

func (p *PullRequest) setSize(z prSize) {
	p.SizeClass, p.SizeLines, p.SizeFiles, p.SizeOf = z.Class, z.Lines, z.Files, z.Of
	drop := func(names []string) []string {
		var out []string
		for _, n := range names {
			if !isSizeLabel(n) || n == sizeLabels[z.Class] {
				out = append(out, n)
			}
		}
		return out
	}
	p.Labels, p.LabelsSeen = drop(p.Labels), drop(p.LabelsSeen)
}

func (p PullRequest) measured() prSize {
	return prSize{p.SizeClass, p.SizeLines, p.SizeFiles, p.SizeOf}
}

// SetPRSize records a new measurement of a pull request and touches nothing else of its row but the size labels
// that are no longer true.
func (s *MemStore) SetPRSize(ctx context.Context, productID, key string, z prSize) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.pullRequests[key]
	if !ok || cur.ProductID != productID {
		return Result{}, ErrNotFound
	}
	if cur.measured() == z {
		return Result{}, nil
	}
	cur.setSize(z)
	s.pullRequests[key] = cur
	return Result{PullRequests: []PullRequest{cur}}, nil
}

func (s *ArcadeStore) SetPRSize(ctx context.Context, productID, key string, z prSize) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.SetPRSize(ctx, productID, key, z) })
}

func (readOnly) SetPRSize(context.Context, string, string, prSize) (Result, error) {
	return Result{}, reject(replayRefusal)
}

// sizeRowLocked puts an opened pull request's measurement on its row, and whether its first review was left out
// because of it. It answers whether the row changed. s.mu is held.
func (s *MemStore) sizeRowLocked(row *PullRequest, ev PREvent) bool {
	if ev.Size.Of == "" || row.Kind != PRKindReview {
		return false
	}
	skipped := ev.Size.huge() && s.taskByDedupKeyLocked(ev.Key(prJobReviewer)) == nil
	if row.measured() == ev.Size && row.SizeSkipped == skipped && row.State != PRStateClosed {
		return false
	}
	row.setSize(ev.Size)
	row.SizeSkipped = skipped
	if row.State == PRStateClosed { // reopened: the poll must follow it again
		row.State, row.FinalAt = PRStateOpen, 0
	}
	s.pullRequests[row.Key] = *row
	return true
}

// sizeText is a measured size as the drawer shows it.
func sizeText(r PullRequest) string {
	if r.SizeOf == "" {
		return ""
	}
	return fmt.Sprintf("%s · %d line%s in %d file%s", r.SizeClass, r.SizeLines, pluralS(r.SizeLines), r.SizeFiles, pluralS(r.SizeFiles))
}
