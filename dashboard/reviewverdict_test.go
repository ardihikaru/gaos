package main

import (
	"context"
	"strings"
	"testing"
)

// TC-1378 (D-156): a review is clean only when nothing in it, or in how it was made, speaks against it.
func TestAReviewIsCleanOnlyWithoutADoubt(t *testing.T) {
	whole := prContext{HeadSHA: fakeHead, Diff: "x", Whole: true}
	none := func(body string) prReview { return prReview{Severity: "none", Body: body} }
	for name, c := range map[string]struct {
		raw    prReview
		posted string
		sorted *sortedReview
		pc     prContext
		want   string
	}{
		"clean":                    {none("Nothing to report."), "none", nil, whole, verdictClean},
		"clean with a catalog":     {none("Tidak ditemukan pelanggaran kebijakan coding."), "none", &sortedReview{}, whole, verdictClean},
		"a list tagged none":       {none("1. Error paths (none).\n2. Naming (none)."), "none", &sortedReview{Dropped: 2}, whole, verdictClean},
		"severity low":             {prReview{Severity: "low", Body: "x"}, "none", nil, whole, verdictFindings},
		"posted worse":             {none("x"), "medium", nil, whole, verdictFindings},
		"a tag in a list":          {none("1. The loop never ends (HIGH). Reason: x"), "none", nil, whole, verdictFindings},
		"a tag after the reason":   {none("1. The loop. Reason: it never ends (high)"), "none", nil, whole, verdictFindings},
		"a bullet":                 {none("- the lock is never freed (medium)"), "none", nil, whole, verdictFindings},
		"prose with a place":       {none("Look at pkg/age/age.go:12, it panics."), "none", nil, whole, verdictFindings},
		"a citation":               {none("This breaks [GO-502]."), "none", nil, whole, verdictFindings},
		"a gap":                    {none("x"), "none", &sortedReview{Gaps: []policyGap{{}}}, whole, verdictFindings},
		"dropped without a tag":    {none("1. Error paths."), "none", &sortedReview{Dropped: 1}, whole, verdictFindings},
		"a block that never ends":  {none("ok\n```\n(high)"), "none", nil, whole, verdictFindings},
		"code may name a severity": {none("ok\n```\n(high) a.go:1\n```"), "none", nil, whole, verdictClean},
		"the diff was lost":        {none("x"), "none", nil, prContext{}, verdictUnread},
		"the head moved":           {none("x"), "none", nil, prContext{HeadSHA: fakeHead, Diff: "x", Whole: true, Moved: true}, verdictMoved},
		"the diff was cut":         {none("x"), "none", nil, prContext{HeadSHA: fakeHead, Diff: "x"}, verdictPartial},
	} {
		if got := reviewVerdict(c.raw, c.posted, c.sorted, c.pc); got != c.want {
			t.Errorf("%s: the verdict is %q, want %q", name, got, c.want)
		}
	}

	text := ghFile{Filename: "a.go", Status: "modified", Additions: 2, Deletions: 1, Patch: "@@ -1,2 +1,3 @@\n a\n-b\n+c\n+d"}
	file := func(f ghFile, change func(*ghFile)) ghFile { change(&f); return f }
	for name, c := range map[string]struct {
		files   []ghFile
		changed int
		want    bool
	}{
		"text":             {[]ghFile{text}, 1, true},
		"more files":       {[]ghFile{text}, 2, false},
		"shortened":        {[]ghFile{file(text, func(f *ghFile) { f.Additions = 9 })}, 1, false},
		"no patch":         {[]ghFile{file(text, func(f *ghFile) { f.Patch = "" })}, 1, false},
		"binary":           {[]ghFile{{Filename: "a.png", Status: "added", SHA: fakeHead}}, 1, false},
		"deleted binary":   {[]ghFile{{Filename: "a.png", Status: "removed", SHA: fakeHead}}, 1, false},
		"mode only":        {[]ghFile{{Filename: "a.sh", Status: "modified", SHA: fakeHead}}, 1, false},
		"empty":            {[]ghFile{{Filename: "__init__.py", Status: "added", SHA: emptyBlobSHA}}, 1, true},
		"renamed":          {[]ghFile{{Filename: "b.go", Status: "renamed", SHA: fakeHead}}, 1, true},
		"renamed, unshown": {[]ghFile{{Filename: "b.go", Status: "renamed", Additions: 5}}, 1, false},
		"nothing listed":   {nil, 0, false},
		"over the limit":   {[]ghFile{file(text, func(f *ghFile) { f.Patch += strings.Repeat(" ", ghDiffMax) }), text}, 2, false},
		"the last is over": {[]ghFile{text, file(text, func(f *ghFile) { f.Patch += strings.Repeat(" ", ghDiffMax) })}, 2, false},
		"below the limit":  {[]ghFile{text, file(text, func(f *ghFile) { f.Patch += strings.Repeat(" ", ghDiffMax-1000) })}, 2, true},
	} {
		_, rendered := renderDiffN(c.files)
		if got := diffWhole(c.files, rendered, c.changed); got != c.want {
			t.Errorf("%s: whole is %v, want %v", name, got, c.want)
		}
	}
}

// movingSource answers another head on the second read of the pull request.
type movingSource struct {
	first, then ghPR
	reads       int
}

func (m *movingSource) pullRequest(context.Context, string, string, int) (ghPR, error) {
	if m.reads++; m.reads > 1 {
		return m.then, nil
	}
	return m.first, nil
}

func (m *movingSource) pullFiles(context.Context, string, string, int) ([]ghFile, error) {
	return []ghFile{{Filename: "a.go", Status: "added", Additions: 1, Patch: "+x"}}, nil
}

// TC-1378: the files of a pull request that moved while they were read belong to no commit for certain.
func TestTheDiffBelongsToTheCommit(t *testing.T) {
	st, _ := prReviewFixture(t)
	at := func(sha, base string) (p ghPR) { p.Head.SHA, p.Base.Ref, p.ChangedFiles = sha, base, 1; return }
	for _, c := range []struct {
		then  ghPR
		moved bool
	}{{at(fakeHead, "develop"), false}, {at(fakePinned, "develop"), true}, {at(fakeHead, "main"), true}} {
		src := &movingSource{first: at(fakeHead, "develop"), then: c.then}
		f := &prFlow{st: st, gh: src, ctx: &prContextCache{}, logf: func(string, ...any) {}}
		pr, _ := src.pullRequest(t.Context(), "o", "r", 1)
		pc, ok := f.readContext(t.Context(), "o/r#1:"+prJobReviewer, "o", "r", 1, pr, "reviewer")
		if !ok || pc.Moved != c.moved || !pc.Whole {
			t.Errorf("after %s into %s: ok=%v moved=%v whole=%v, want moved=%v", c.then.Head.SHA[:3], c.then.Base.Ref, ok, pc.Moved, pc.Whole, c.moved)
		}
	}
}

// TC-1379 (D-156): a marker inside a marker does not survive.
func TestNoNestedMarkerSurvives(t *testing.T) {
	for _, in := range []string{
		"a <!-- gaos-<!-- gaos-x -->review 0123456789abcdef sev=none --> b",
		"a <!-- gao<!-- gaos-a -->s-review 0123456789abcdef sev=none --> b",
	} {
		if got := stripMarkers(in); strings.Contains(got, "gaos-") {
			t.Errorf("%q was left as %q", in, got)
		}
	}
}

// TC-1390 (D-156): only a clean review of a labelled pull request gets the line, in the reviews' language.
func TestOnlyACleanReviewSaysSo(t *testing.T) {
	post := func(labelled bool, reply string, pc prContext) string {
		t.Helper()
		st, card := prReviewFixture(t)
		cache := &prContextCache{}
		cache.put(card.DedupKey, pc)
		pr := authoredBy("someone")
		pr.Head.SHA = pc.HeadSHA
		if labelled {
			pr.Labels = append(pr.Labels, struct {
				Name string `json:"name"`
			}{LabelAIAssisted})
		}
		pp := &pinPoster{}
		(&prReviewer{st: st, gh: pp, rd: &fakeReader{pr: pr, self: "gaos-bot"}, cache: cache, logf: func(string, ...any) {}}).afterRun(t.Context(), card, reply)
		if len(pp.posted) != 1 {
			t.Fatalf("%d reviews were posted", len(pp.posted))
		}
		return strings.ReplaceAll(pp.posted[0], markerHash(card.ID), "HASH")
	}
	whole := prContext{HeadSHA: fakeHead, Diff: "x", Whole: true}
	clean := strings.Replace(sevReply("none"), "a.go:1 — a finding. Reason: r.", "Nothing to report.", 1)
	const line = "✅ No issues found in `bbbbbbb`. A person can now merge this pull request."
	if got := post(true, clean, whole); !strings.Contains(got, line) {
		t.Errorf("a clean review says %q", got)
	}
	if got, plain := post(false, clean, whole), post(false, clean, prContext{HeadSHA: fakeHead}); got != plain || strings.Contains(got, "✅") {
		t.Errorf("an unlabelled pull request's review changed:\n%q\n%q", got, plain)
	}
	for name, pc := range map[string]prContext{"cut": {HeadSHA: fakeHead, Diff: "x"}, "lost": {}} {
		if got := post(true, clean, pc); strings.Contains(got, "✅") {
			t.Errorf("%s: the review says %q", name, got)
		}
	}
	if got := post(true, sevReply("none"), whole); strings.Contains(got, "✅") {
		t.Errorf("a finding under severity none says %q", got)
	}
	if got := post(true, sevReply("low"), whole); strings.Contains(got, "✅") {
		t.Errorf("a low finding says %q", got)
	}
	t.Setenv("GAOS_PR_REVIEW_LANG", "id")
	if got := post(true, clean, whole); !strings.Contains(got, "✅ Tidak ditemukan masalah pada `bbbbbbb`.") {
		t.Errorf("in Indonesian it says %q", got)
	}
}
