package main

import (
	"errors"
	"regexp"
	"strings"
)

// Whether a review found nothing in the whole change (D-156, BR-82, docs/designs/merge-ok.md §3.3). A
// severity of "none" does not say so: it is also the answer when the diff was lost or cut. In doubt a
// review is not clean.

const (
	verdictClean    = "clean"
	verdictFindings = "findings"
	verdictUnread   = "unread"  // it is not certain which commit the AI read
	verdictMoved    = "moved"   // the pull request changed while its files were read
	verdictPartial  = "partial" // the AI did not see the whole change
)

// fileLineRe is a place in the code, such as pkg/age.go:12.
var fileLineRe = regexp.MustCompile(`[\pL\pN_/-]\.[A-Za-z][A-Za-z0-9]*:\d+`)

// diffWhole reports that the first rendered files are all files of the pull request, each with its whole
// change. GitHub leaves out or shortens the patch of a large file and gives none for a binary one, whose
// counts look like those of an empty file.
func diffWhole(files []ghFile, rendered, changed int) bool {
	if changed < 1 || rendered != len(files) || len(files) != changed {
		return false
	}
	for _, f := range files {
		if f.Patch == "" {
			if (f.Status == "renamed" && f.Additions+f.Deletions == 0) ||
				((f.Status == "added" || f.Status == "removed") && f.SHA == emptyBlobSHA) {
				continue
			}
			return false
		}
		plus, minus := 0, 0
		for _, l := range strings.Split(f.Patch, "\n") {
			switch {
			case strings.HasPrefix(l, "+"):
				plus++
			case strings.HasPrefix(l, "-"):
				minus++
			}
		}
		if plus != f.Additions || minus != f.Deletions {
			return false
		}
	}
	return true
}

// reviewVerdict judges a review by the AI's own text, before any sorting. posted is the severity that is
// posted; sorted is nil without a policy catalog.
func reviewVerdict(raw prReview, posted string, sorted *sortedReview, pc prContext) string {
	switch {
	case raw.Severity != "none" || posted != "none" || saysFinding(raw.Body):
		return verdictFindings
	case sorted != nil && (len(sorted.Gaps) > 0 || sorted.Injection || sorted.Dropped > 0 && !allTaggedNone(raw.Body)):
		return verdictFindings
	case pc.HeadSHA == "" || pc.Diff == "":
		return verdictUnread
	case pc.Moved:
		return verdictMoved
	case !pc.Whole:
		return verdictPartial
	}
	return verdictClean
}

// reviewClears reports whether a re-review found nothing of medium or worse, by the AI's own text and not
// only by the severity it names (D-158, BR-83). In doubt it does not clear.
func reviewClears(raw prReview, posted string, sorted *sortedReview) bool {
	small := func(sev string) bool { return sev == "none" || sev == "low" }
	if !small(raw.Severity) || !small(posted) || hidesFinding(raw.Body) {
		return false
	}
	preamble, items := reviewItems(raw.Body)
	tagged := true
	for _, it := range items {
		tagged = tagged && small(headSeverity(it))
	}
	switch {
	case raw.Severity == "none" && saysFinding(raw.Body):
		return false
	case raw.Severity == "low" && (len(items) == 0 || !tagged || saysFinding(strings.Join(preamble, "\n"))):
		return false
	case sorted != nil && (len(sorted.Gaps) > 0 || sorted.Injection || sorted.Dropped > 0 && !tagged):
		return false
	}
	return true
}

// hidesFinding looks, outside code blocks, for a severity of medium or worse and the injection finding. A code
// block that never ends could hide the rest.
func hidesFinding(body string) bool {
	in := false
	for _, l := range strings.Split(body, "\n") {
		if fenceLineRe.MatchString(l) {
			in = !in
			continue
		}
		if in {
			continue
		}
		for _, m := range alertTag.FindAllStringSubmatch(l, -1) {
			if prSeverityRank(strings.ToLower(m[1])) >= prSeverityRank("medium") {
				return true
			}
		}
		if hasLabel(citationsIn(l), citeInjection) {
			return true
		}
	}
	return in
}

// saysFinding looks for the marks of a finding anywhere outside code blocks, in whatever form.
func saysFinding(body string) bool {
	in := false
	for _, l := range strings.Split(body, "\n") {
		if fenceLineRe.MatchString(l) {
			in = !in
			continue
		}
		if in {
			continue
		}
		for _, m := range alertTag.FindAllStringSubmatch(l, -1) {
			if !strings.EqualFold(m[1], "none") {
				return true
			}
		}
		if fileLineRe.MatchString(l) || policyCitationRe.MatchString(l) {
			return true
		}
	}
	return in // a block that never ends could hide the rest
}

func allTaggedNone(body string) bool {
	_, items := reviewItems(body)
	for _, it := range items {
		if headSeverity(it) != "none" {
			return false
		}
	}
	return true
}

// cleanLine is the line GAOS adds to a clean review of an agent's pull request.
func cleanLine(lang, commit string) string {
	c := "`" + firstN(commit, 7) + "`"
	if lang == "id" {
		return "\n\n✅ Tidak ditemukan masalah pada " + c + ". Pull request ini dapat di-merge oleh seseorang."
	}
	return "\n\n✅ No issues found in " + c + ". A person can now merge this pull request."
}

// errNoVerdictKept says that a verdict could not be stored, so nothing may say that a review was clean.
var errNoVerdictKept = errors.New("the verdict could not be stored")

// verdictSentence is what the operator reads of a review that was not clean.
func verdictSentence(verdict, severity string) string {
	switch verdict {
	case verdictFindings:
		if prSeverityRank(severity) > prSeverityRank("none") {
			return "The AI reported a " + severity + " issue."
		}
		return "The AI reported something that needs a person."
	case verdictUnread, verdictMoved:
		return "It is not certain which commit the AI read."
	case verdictPartial:
		return "The AI did not see the whole change."
	}
	return "It is not known what the AI read."
}
