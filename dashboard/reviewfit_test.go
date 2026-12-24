package main

import (
	"fmt"
	"strings"
	"testing"
)

// A review longer than GAOS posts is shortened, not thrown away (D-179).

// longFinding is a covered finding of about n bytes.
func longFinding(num int, sev string, n int) string {
	return fmt.Sprintf("%d. svc/a.go:%d [GO-1] — point-%d (%s).\n   Reason: %s\n   Reference: https://docs.example.test/p#go-1\n   ```go\n   x()\n   ```\n   Note: after-%d.",
		num, num, num, sev, strings.Repeat("r", n), num)
}

// TC-1531
func TestALongReviewKeepsItsMostSeriousFindings(t *testing.T) {
	body := func(items ...string) string { return strings.Join(items, "\n") }
	short := prReview{Severity: "low", Body: "Words.\n" + longFinding(1, "low", 10) + "\nBye."}
	if got, left, err := fitReview(short); err != nil || left != 0 || got != short {
		t.Errorf("a short review was changed: %d left out, %v", left, err)
	}

	long := prReview{Severity: "critical", Body: body("Intro words.", longFinding(1, "low", 100), longFinding(2, "medium", 5000), longFinding(3, "high", 7000),
		longFinding(4, "medium", 5000), longFinding(5, "critical", 3000), "Closing words.")}
	got, left, err := fitReview(long)
	if err != nil || left != 2 || got.Severity != "critical" || len(got.Body) > prReviewMaxBody {
		t.Fatalf("%d left out, severity %s, %d bytes, %v; want 2, critical, at most %d", left, got.Severity, len(got.Body), err, prReviewMaxBody)
	}
	_, items := reviewItems(got.Body)
	if len(items) != 3 || !strings.HasPrefix(items[0][0], "1. svc/a.go:2 ") || !strings.HasPrefix(items[1][0], "2. svc/a.go:3 ") || !strings.HasPrefix(items[2][0], "3. svc/a.go:5 ") {
		t.Errorf("the findings kept are not 2, 3 and 5 in their order, numbered again: %d", len(items))
	}
	// The short low finding would fit, and stays out: a medium one was left out before it.
	if strings.Contains(got.Body, "point-1 ") || strings.Contains(got.Body, "point-4 ") {
		t.Error("a finding stayed although a more serious one, or an earlier one alike, was left out")
	}
	if strings.Contains(got.Body, "Intro") || strings.Contains(got.Body, "Closing") {
		t.Error("the words around the findings stayed")
	}
	if !strings.Contains(got.Body, "after-3.") {
		t.Error("a finding lost the note after its code block")
	}

	// A finding without a severity counts as the review's.
	untagged := prReview{Severity: "high", Body: body(longFinding(1, "medium", 9000), strings.Replace(longFinding(2, "high", 9000), " (high)", "", 1))}
	if got, left, err := fitReview(untagged); err != nil || left != 1 || !strings.Contains(got.Body, "point-2") {
		t.Errorf("the finding without a severity was left out: %d, %v", left, err)
	}
	for name, rv := range map[string]prReview{
		"no finding":        {Severity: "low", Body: strings.Repeat("a", prReviewMaxBody+1)},
		"the worst too big": {Severity: "high", Body: body(longFinding(1, "low", 10), longFinding(2, "high", prReviewMaxBody))},
	} {
		if _, _, err := fitReview(rv); err == nil {
			t.Errorf("%s: must be refused", name)
		}
	}
	if leftOutLine("en", 0) != "" || !strings.Contains(leftOutLine("id", 2), "2 temuan lain") {
		t.Error("the line about what was left out is wrong")
	}
}

// TC-1532
func TestALongReviewIsPostedShortened(t *testing.T) {
	long := longFinding(1, "medium", 9000) + "\n" + longFinding(2, "high", 9000)
	e := newGapEnv(t)
	c := e.run("high", long)
	if len(e.fp.posted) != 1 {
		t.Fatalf("posted %d reviews, want 1; the card is %s %q", len(e.fp.posted), c.Status, c.BlockReason)
	}
	post := e.fp.posted[0]
	if !strings.Contains(post, "point-2") || strings.Contains(post, "point-1") || !strings.Contains(post, "1 more finding(s) are not shown") || !strings.Contains(post, "sev=high") {
		t.Errorf("the post does not hold the high finding, the line and the marker alone: %.200q", post)
	}
	if c.Status != StatusReview || !hasLabel(c.Labels, LabelPRReviewNeedsManual) || e.alert != 1 {
		t.Errorf("the card is %s %v with %d alert(s)", c.Status, c.Labels, e.alert)
	}
	// A re-review is asked about what was posted, not about what nobody saw.
	if got := reviewPoints(prReview{Severity: "high", Body: long}, codingPolicyHeading+"\n## GO-1\n"); len(got) != 1 || !strings.Contains(got[0], "point-2") {
		t.Errorf("a re-review gets %d earlier point(s), want the posted one", len(got))
	}

	// The whole review is read before it is shortened: a gap and a secret in its least serious part still count.
	e = newGapEnv(t)
	if e.run("critical", long+"\n"+strings.Replace(gapFinding, "2. ", "3. ", 1)); len(e.proposals(t)) != 1 || strings.Contains(strings.Join(e.fp.posted, ""), "race") {
		t.Error("the finding no policy covers was lost or posted")
	}
	e = newGapEnv(t)
	c = e.run("high", strings.Replace(long, "Note: after-1.", "API_TOKEN=abcdef123456789", 1))
	if len(e.fp.posted) != 0 || !hasLabel(c.Labels, LabelPRReviewNeedsManual) {
		t.Errorf("a review with a secret in a finding left out was posted, or not held: %v", c.Labels)
	}

	// What cannot be shortened fails as before.
	e = newGapEnv(t)
	if c = e.run("high", longFinding(1, "high", prReviewMaxBody)); c.Status != StatusFailed || c.BlockReason != "review-unreadable" || len(e.fp.posted) != 0 {
		t.Errorf("a finding too long alone: the card is %s %q", c.Status, c.BlockReason)
	}
}
