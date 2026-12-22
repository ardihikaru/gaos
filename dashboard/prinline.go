package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Findings on the line (D-148, docs/designs/pr-review-inline.md §4): a review body is split into
// comments on lines the pull request's diff shows, and a summary that carries everything else. All of
// it is pure: what is posted, and whether, is afterRun's.

// inlineCommentMax bounds the comments of one review; the findings past it stay in the summary.
const inlineCommentMax = 30

// inlineBulletMax bounds one summary bullet's text, in bytes.
const inlineBulletMax = 200

// inlineComment is one comment on a line of the new version of a file.
type inlineComment struct {
	Path string
	Line int
	Body string
}

var (
	hunkHeaderRe = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@`)
	fenceLineRe  = regexp.MustCompile("^\\s*(?:```|~~~)")
	// itemAnchorRe is a finding's own "N. path:line", the path or the whole anchor optionally in
	// backticks or bold, the line optionally a range (its first number counts).
	itemAnchorRe = regexp.MustCompile("^\\d+[.)]\\s+[*`]*([^\\s`:*]+)`?:(\\d+)(?:\\s*[-–]\\s*\\d+)?[*`]*")
	// suggestionFenceRe is a fence GitHub would show as a change to commit with one click.
	suggestionFenceRe = regexp.MustCompile("(?i)^([\\s>*+-]*(?:`{3,}|~{3,}))\\s*suggestion.*$")
)

// patchLines are the new-side line numbers a unified diff shows: its added and context lines. A
// header it cannot read ends the file, because the numbers after it would be guesses.
func patchLines(patch string) map[int]bool {
	out := map[int]bool{}
	n, in := 0, false
	for _, l := range strings.Split(patch, "\n") {
		if strings.HasPrefix(l, "@@") {
			m := hunkHeaderRe.FindStringSubmatch(l)
			if m == nil {
				return out
			}
			n, _ = strconv.Atoi(m[1])
			in = true
			continue
		}
		if in && (strings.HasPrefix(l, "+") || strings.HasPrefix(l, " ")) {
			out[n] = true
			n++
		}
	}
	return out
}

// diffLines is patchLines for every file of a pull request.
func diffLines(files []ghFile) map[string]map[int]bool {
	out := map[string]map[int]bool{}
	for _, f := range files {
		if m := patchLines(f.Patch); len(m) > 0 {
			out[f.Filename] = m
		}
	}
	return out
}

// reviewItems splits a review body into its preamble and its numbered findings, each as its lines. A
// number inside a code fence starts no finding; when the body's fences do not pair up, or one would hold a
// line that is plainly a finding (a number with a citation or a severity), they are ignored,
// so an unclosed one cannot swallow the findings after it.
func reviewItems(body string) (preamble []string, items [][]string) {
	lines := strings.Split(body, "\n")
	fences := 0
	for _, l := range lines {
		if fenceLineRe.MatchString(l) {
			fences++
		}
	}
	paired, inFence := fences%2 == 0, false
	for _, l := range lines {
		if fenceLineRe.MatchString(l) {
			inFence = !inFence
		} else if inFence && alertItemStart.MatchString(l) && (policyCitationRe.MatchString(l) || alertTag.MatchString(l)) {
			paired = false // two findings that each forgot to close a fence: this one is a finding, not code
		}
	}
	inFence = false
	for _, l := range lines {
		if paired && fenceLineRe.MatchString(l) {
			inFence = !inFence
		} else if !inFence && alertItemStart.MatchString(l) {
			items = append(items, nil)
		}
		if len(items) == 0 {
			preamble = append(preamble, l)
			continue
		}
		items[len(items)-1] = append(items[len(items)-1], l)
	}
	return preamble, items
}

// itemAnchor reads a finding's path and line, and the text after them.
func itemAnchor(first string) (path string, line int, rest string, ok bool) {
	loc := itemAnchorRe.FindStringSubmatchIndex(first)
	if loc == nil {
		return "", 0, "", false
	}
	n, err := strconv.Atoi(first[loc[4]:loc[5]])
	if err != nil || n <= 0 {
		return "", 0, "", false
	}
	rest = strings.TrimLeft(first[loc[1]:], " \t:—–-")
	return first[loc[2]:loc[3]], n, rest, true
}

// plainFences takes the suggestion tag off every fence.
func plainFences(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = suggestionFenceRe.ReplaceAllString(l, "$1")
	}
	return out
}

// splitReview turns a review body into the comments GAOS can put on a line and the summary that goes
// with them. lines are the lines the diff shows. With no such comment the summary is the body itself.
func splitReview(body string, lines map[string]map[int]bool, lang string) (string, []inlineComment) {
	preamble, items := reviewItems(body)
	var comments []inlineComment
	var bullets, rest []string
	for _, it := range items {
		path, line, head, ok := itemAnchor(it[0])
		if !ok || !lines[path][line] || len(comments) >= inlineCommentMax {
			rest = append(rest, strings.TrimSpace(strings.Join(it, "\n")))
			continue
		}
		text := strings.TrimSpace(head + "\n" + strings.Join(plainFences(dedent(it[1:])), "\n"))
		if text == "" {
			rest = append(rest, strings.TrimSpace(strings.Join(it, "\n")))
			continue
		}
		comments = append(comments, inlineComment{Path: path, Line: line, Body: text})
		b := fmt.Sprintf("- `%s:%d` %s", path, line, capBytes(head, inlineBulletMax))
		if len(head) > inlineBulletMax {
			b += "..."
		}
		bullets = append(bullets, strings.TrimSpace(b))
	}
	if len(comments) == 0 {
		return body, nil
	}
	head := fmt.Sprintf("GAOS found %d point(s); %d are on the lines.", len(items), len(comments))
	if lang == "id" {
		head = fmt.Sprintf("GAOS menemukan %d temuan; %d ada di barisnya.", len(items), len(comments))
	}
	var parts []string
	if p := strings.TrimSpace(strings.Join(preamble, "\n")); p != "" {
		parts = append(parts, p)
	}
	parts = append(parts, head, strings.Join(bullets, "\n"))
	parts = append(parts, rest...)
	return strings.Join(parts, "\n\n"), comments
}
