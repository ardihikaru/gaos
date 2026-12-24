package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// A review longer than GAOS posts is shortened, not thrown away (D-179).

// fitReview takes the least serious findings off a review whose body is past prReviewMaxBody, and answers how
// many. No finding left out is more serious than one that stays; of two alike, the earlier stays. The severity
// stays: the worst finding is never left out. A review with nothing to take off, or whose worst finding alone is
// too long, is refused.
func fitReview(rv prReview) (prReview, int, error) {
	if len(rv.Body) <= prReviewMaxBody {
		return rv, 0, nil
	}
	tooLong := fmt.Errorf("the review body is longer than %d characters and cannot be shortened", prReviewMaxBody)
	_, items := reviewItems(rv.Body)
	if len(items) == 0 {
		return prReview{}, 0, tooLong
	}
	// A finding without a severity of its own counts as the review's: it is never left out for lack of a tag.
	rank := func(i int) int {
		if sev := headSeverity(items[i]); sev != "" {
			return prSeverityRank(sev)
		}
		return prSeverityRank(rv.Severity)
	}
	order := make([]int, len(items))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return rank(order[a]) > rank(order[b]) })
	// The words around the findings go: they may speak of what was left out.
	text := func(i int) string {
		it := items[i]
		if i == len(items)-1 {
			it = withoutClosing(it)
		}
		return strings.TrimRight(strings.Join(it, "\n"), " \t\r\n")
	}
	const perItem = 8 // a longer number, and the blank line between two findings
	size, stays := 0, 0
	for _, i := range order {
		// The first that does not fit ends it: a later, shorter one would outrank a more serious one.
		if size += len(text(i)) + perItem; size > prReviewMaxBody {
			break
		}
		stays++
	}
	if stays == 0 {
		return prReview{}, 0, tooLong
	}
	keep := order[:stays]
	sort.Ints(keep)
	var out []string
	for n, i := range keep {
		out = append(out, itemNumberRe.ReplaceAllString(text(i), strconv.Itoa(n+1)+"$1 "))
	}
	return prReview{Severity: rv.Severity, Body: strings.Join(out, "\n\n")}, len(items) - stays, nil
}

// leftOutLine tells the author that the review had more, or "".
func leftOutLine(lang string, left int) string {
	if left <= 0 {
		return ""
	}
	if lang == "id" {
		return fmt.Sprintf("\n\n%d temuan lain tidak ditampilkan karena review ini terlalu panjang. Tidak ada yang lebih parah dari temuan di atas.", left)
	}
	return fmt.Sprintf("\n\n%d more finding(s) are not shown because this review was too long. None is more serious than those above.", left)
}

// postedReview is the review of a stored reply as afterRun posted it, for whoever reads it again later. Only a
// long one is touched.
func postedReview(rv prReview, prompt string) prReview {
	if len(rv.Body) <= prReviewMaxBody {
		return rv
	}
	long := prReview{Severity: rv.Severity, Body: stripMarkers(rv.Body)}
	if strings.Contains(prompt, codingPolicyHeading) {
		known := map[string]string{}
		for _, id := range citationsIn(long.Body) {
			if id != citeGeneral && id != citeInjection && !proposalIDRe.MatchString(id) && strings.Contains(prompt, id) {
				known[id] = ""
			}
		}
		long = sortReview(long, known, "en").Kept
	}
	if fitted, _, err := fitReview(long); err == nil {
		return fitted
	}
	return rv
}
