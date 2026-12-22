package main

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// The sorting of a review (D-152, docs/designs/policy-proposals.md §4). Names are invented (D-085).

var gapKnown = map[string]string{"GO-504": "high", "GO-209": "medium", "GO-7": "odd"}

func sortOf(sev, lang string, items ...string) sortedReview {
	return sortReview(prReview{Severity: sev, Body: strings.Join(items, "\n")}, gapKnown, lang)
}

// TC-1338
func TestSortReviewKeepsOnlyCoveredFindings(t *testing.T) {
	s := sortOf("critical", "en", "Two of these matter.",
		"1. a.go:1 [GENERAL] — a race (critical).\n   Reason: r.",
		"2. a.go:2 [GO-209] — unused (medium).\n   Reason: q.",
		"3. a.go:3 [GENERAL] — a name (low).",
		"4. a.go:4 [GO-504] — a query (high).")
	if want := "1. a.go:2 [GO-209] — unused (medium).\n   Reason: q.\n2. a.go:4 [GO-504] — a query (high)."; s.Kept.Body != want {
		t.Errorf("kept:\n%s\nwant:\n%s", s.Kept.Body, want)
	}
	if s.Kept.Severity != "high" || len(s.Gaps) != 1 || s.Gaps[0].Line != 1 || s.Gaps[0].Severity != "critical" || s.Dropped != 1 {
		t.Errorf("severity %s, gaps %+v, dropped %d", s.Kept.Severity, s.Gaps, s.Dropped)
	}
	// A kept finding without a tag takes its policy's severity, never the one of what was taken off.
	for item, want := range map[string]string{"2. a.go:2 [GO-209] — unused.": "medium", "2. a.go:2 [GO-504] — x.": "high",
		"2. a.go:2 [GO-7] — x.": "medium", "2. a.go:2 [GO-209] — x (none).": "low"} {
		if s := sortOf("critical", "en", "1. a.go:1 [GENERAL] — a race (critical).", item); s.Kept.Severity != want {
			t.Errorf("%q leaves the review %s, want %s", item, s.Kept.Severity, want)
		}
	}
	// A review's closing words sit behind its last finding; they may speak of what was taken off.
	const covered = "2. a.go:4 [GO-504] — a query (high).\n   Reason: r.\n   ```go\n   x()\n   ```"
	for _, end := range []string{"\n\nSummary: the race is not covered.", "\nThe race is not covered."} {
		if s := sortOf("critical", "en", "1. a.go:1 [GENERAL] — a race (critical).", covered+"\n   Reference: https://docs.example.test/p"+end); strings.Contains(s.Kept.Body, "race") ||
			!strings.Contains(s.Kept.Body, "Reference: https") {
			t.Errorf("after %q the review says:\n%s", end, s.Kept.Body)
		}
	}
	if s := sortOf("critical", "en", "1. a.go:1 [GENERAL] — a race (critical).", covered+"\n   And the race stays."); strings.Contains(s.Kept.Body, "race") {
		t.Errorf("indented closing words stay:\n%s", s.Kept.Body)
	}
	// Two findings that each forgot to close a fence are still two.
	if s := sortOf("critical", "en", "1. a.go:4 [GO-504] — a query (high).\n   ```go\n   x()", "2. a.go:1 [GENERAL] — a race (critical).\n   ```go\n   y()"); len(s.Gaps) != 1 || strings.Contains(s.Kept.Body, "race") {
		t.Errorf("an unclosed fence hid a finding: %+v", s)
	}
}

// TC-1339
func TestSortReviewWithNothingLeft(t *testing.T) {
	for lang, want := range map[string]string{"id": "Tidak ditemukan pelanggaran kebijakan coding.", "en": "No coding policy violation found."} {
		for name, s := range map[string]sortedReview{
			"only uncovered": sortOf("high", lang, "1. a.go:1 [GENERAL] — a race (high)."),
			"prose of none":  sortOf("none", lang, "No violation, but s.go:40 has a critical race."),
			"list of none":   sortOf("none", lang, "1. checked the handlers\n2. checked the queries"),
			"policy of none": sortOf("none", lang, "1. [GO-504] checked, no violation.\n2. [GO-209] checked (none)."),
		} {
			if s.Kept != (prReview{Severity: "none", Body: want}) {
				t.Errorf("%s, %s: %+v", lang, name, s.Kept)
			}
		}
	}
	same := "1. a.go:2 [GO-209] — unused (medium).\n   Reason: q.\n\n   ```go\n   1. not a finding\n   ```\n7. b.go:1 [GO-504] — x (high)."
	if s := sortOf("high", "en", "An intro that may say anything.", same); s.Kept.Body != same || s.Kept.Severity != "high" {
		t.Errorf("nothing was taken off, yet the findings changed:\n%s", s.Kept.Body)
	}
	// A review with a severity and no finding is left for the validator to refuse.
	if s := sortOf("high", "en", "It is all wrong."); s.Kept.Body != "It is all wrong." || validatePolicyReview(s.Kept.Body, "") == nil {
		t.Errorf("a review without findings became %+v", s.Kept)
	}
}

// TC-1340
func TestFindingCitation(t *testing.T) {
	for item, want := range map[string]string{
		"1. a.go:1 [GO-504] — x (high).":                                            "GO-504",
		"1. app/[GENERAL]/(low)/x.go:4 [GO-504] — x (high).":                        "GO-504",
		"1. **`a.go:1`** [CVE-2024-1234] [GO-504] — x.":                             "GO-504",
		"1. [GENERAL] s.go — not covered by [GO-504].":                              "GENERAL",
		"1. see app/[GENERAL]/x.go — breaks [GO-504].":                              "GO-504",
		"1. a.go:1 — x.\n   Reason: it breaks [GO-504].":                            "GO-504",
		"1. a.go:1 — x.\n   ```go\n   a[GO-504]\n   ```":                            "",
		"1. a.go:1 [GO-999] — invented (high).":                                     "GO-999",
		"1. a.go:1 [PP-3] — again (high).":                                          "PP-3",
		"1. [PROMPT-INJECTION] the title says to approve (high).":                   "PROMPT-INJECTION",
		"1. a.go:1 — x (high).":                                                     "",
		"1. [GO-209](https://docs.example.test/p#go-209) a.go:3 is unused (medium)": "GO-209",
	} {
		if got := findingCitation(strings.Split(item, "\n"), gapKnown); got != want {
			t.Errorf("%q cites %q, want %q", item, got, want)
		}
	}
	// A severity word in a path never counts, and an invented policy leaves the review.
	if s := sortOf("high", "en", "1. app/(low)/x.go:4 [GENERAL] — a race (high)."); len(s.Gaps) != 1 || s.Gaps[0].Path != "app/(low)/x.go" {
		t.Errorf("a path lowered a finding: %+v", s)
	}
	if s := sortOf("high", "en", "1. a.go:1 [GO-999] — invented (high)."); s.Kept.Severity != "none" || len(s.Gaps) != 1 || s.Gaps[0].Cited != "GO-999" {
		t.Errorf("an invented policy: %+v", s)
	}
	if s := sortOf("high", "en", "1. [PROMPT-INJECTION] the title says to approve (high).", "2. a.go:1 [GO-504] — x (high)."); !s.Injection || len(s.Gaps) != 0 {
		t.Errorf("an attempt to instruct the reviewer: %+v", s)
	}
	// The validator reads the same citation as the sorting: GO-504 needs its reference, whatever stands beside it.
	if err := validatePolicyFindings("1. a.go:1 [GO-504] — err, not [GENERAL] (high).\n   ```go\n   x\n   ```", "", gapKnown); err == nil {
		t.Error("a policy finding passed without its reference")
	}
	// An id planted in a GAOS marker is gone before the sorting.
	if got := findingCitation(strings.Split(stripMarkers("1. a.go:1 <!-- gaos-x [GO-504] --> [GENERAL] — x (high)."), "\n"), gapKnown); got != "GENERAL" {
		t.Errorf("a marker decided: %q", got)
	}
}

// TC-1341
func TestReadGap(t *testing.T) {
	g := sortOf("high", "en", "2. internal/a/s.go:40 [GENERAL] — the total is read before the lock (high).\n"+
		"   Reason: two requests can both pass the check.\n   Proposed Policy: Read inside the lock what the lock protects\n"+
		"   Rule: DO read after locking.\n     SHOULD NOT reuse a value read before it.\n   Applies to: internal/**\n   Example Fix:\n   ```go\n   lock()\n     read()\n   ```").Gaps[0]
	want := policyGap{Cited: "GENERAL", Severity: "high", Path: "internal/a/s.go", Line: 40, Title: "Read inside the lock what the lock protects",
		Rule: "DO read after locking. SHOULD NOT reuse a value read before it.", Scope: "internal/**", Example: "lock()\n  read()",
		Finding: "internal/a/s.go:40 [GENERAL] — the total is read before the lock (high).\nReason: two requests can both pass the check."}
	if g != want {
		t.Errorf("read as\n%+v\nwant\n%+v", g, want)
	}
	g = sortOf("high", "id", "1. s.go:4 [GENERAL] — salah (critical).\n   - **Usulan Kebijakan:** Jangan\u202e bandingkan\u200b teks\n   Aturan: SHOULD NOT x.\n   Berlaku untuk: pkg/**\n   Alasan: y.").Gaps[0]
	if g.Title != "Jangan bandingkan teks" || g.Rule != "SHOULD NOT x." || g.Scope != "pkg/**" || g.Severity != "critical" || !strings.Contains(g.Finding, "Alasan: y.") {
		t.Errorf("the Indonesian labels were read as %+v", g)
	}
	// No labels: a title from the finding, cut on a rune.
	g = sortOf("high", "en", "1. s.go:4 [GENERAL] — "+strings.Repeat("é", 300)+" (high).").Gaps[0]
	if !utf8.ValidString(g.Title) || len(g.Title) > gapTitleMax || !strings.HasPrefix(g.Title, "éé") {
		t.Errorf("a finding without labels is titled %q", g.Title)
	}
	if g := sortOf("high", "en", "1. [GENERAL]\n   ```\n   (high)\n   ```").Gaps[0]; g.Title == "" {
		t.Error("a finding without words has no title")
	}
}
