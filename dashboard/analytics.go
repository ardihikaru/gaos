package main

import (
	"fmt"
	"html/template"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The Analytics page (D-163, docs/designs/analytics.md §5): which coding policies are broken, where, by whom and
// when. This file counts; analytics_view.go adds the addresses, names and titles.

// AnalyticsPage is what templates/analytics.html reads. Every text is ready to print.
type AnalyticsPage struct {
	Filter AnalyticsFilter
	Enter  bool // the page was opened without a filter: the bars grow once

	Periods []AnalyticsLink   // Day, Week, Month, Year
	Repos   []AnalyticsOption // "All repositories" first
	Range   string            // "last 30 days"
	Zone    string            // the zone the days are in
	Missing int               // posted reviews that are not counted yet

	Empty bool // no row at all, whatever the filter

	Violations  int
	Delta       string // "12% more than the 30 days before"; or why there is none
	DeltaKind   string // "up" | "down" | "same" | "none"
	Reviewed    int    // pull requests
	Clean       int
	CleanShare  string // "64%", or "–" when nothing was reviewed
	PolicyCount int    // distinct codes

	Trend    []AnalyticsColumn
	TrendTop int // the scale's upper end, a round number

	RepoCards []AnalyticsRepo
	Policies  []AnalyticsBar // at most 10

	ShowPeople bool           // false: the viewer is not an auto-fix admin, and People is empty
	People     []AnalyticsBar // the ten largest
	MorePeople []AnalyticsBar

	Heat AnalyticsHeat
}

// AnalyticsFilter is the page's address, validated.
type AnalyticsFilter struct {
	By       string // "day" | "week" | "month" | "year"
	Repo     string // "" for all
	AllCodes bool
}

// AnalyticsLink is one choice: Href is the page's address, Get the fragment's.
type AnalyticsLink struct {
	Label, Href, Get string
	On               bool
}

// AnalyticsOption is one entry of the repository select.
type AnalyticsOption struct {
	Value, Label string
	On           bool
}

// AnalyticsColumn is one bucket of the trend.
type AnalyticsColumn struct {
	Label  string // under the column; "" when it would be too dense
	Full   string // "Thursday 24 December 2026"
	N      int
	Height template.CSS // height:NN%
	Mark   bool         // the number is printed on the column
}

// AnalyticsBar is one horizontal bar.
type AnalyticsBar struct {
	Key   string // the policy code or the login
	Label string // the policy's title or the person's name; "" when not known
	Note  string // a second line
	N     int
	Share string       // "18% of all violations"
	Width template.CSS // width:NN%
}

// AnalyticsRepo is one repository's card.
type AnalyticsRepo struct {
	Name     string
	N        int
	Reviewed int    // pull requests
	Note     string // why there are no bars; "" when there are
	Bars     []AnalyticsBar
	More     int // policies beyond the five shown
}

// AnalyticsHeat is the heatmap.
type AnalyticsHeat struct {
	Cols    []AnalyticsColumn // Label and Full only
	Rows    []AnalyticsHeatRow
	Hidden  int    // rows not shown
	All     string // the page address that shows every row; "" when none is hidden
	AllGet  string
	Largest int // the largest cell
}

type AnalyticsHeatRow struct {
	Code, Title string
	N           int
	Cells       []AnalyticsCell
}

// AnalyticsCell is one bucket of one policy; Level is 0 (none) to 5.
type AnalyticsCell struct {
	N, Level int
}

const (
	analyticsTop      = 10 // policies, and developers before the rest is folded
	analyticsRepoTop  = 5
	analyticsHeatRows = 20
	analyticsNoBefore = "no full earlier period to compare"

	// The two bars that are not a person. "~" is in no login, so neither can meet one.
	analyticsAuto     = "~auto"
	analyticsNoAuthor = "~none"
)

// analyticsSpan is one choice of buckets.
type analyticsSpan struct {
	By, Label, Range, Before string
	N                        int // buckets, and as many before
	Step                     int // one label under so many columns
}

var analyticsSpans = []analyticsSpan{
	{"day", "Day", "last 30 days", "the 30 days before", 30, 5},
	{"week", "Week", "last 26 weeks", "the 26 weeks before", 26, 5},
	{"month", "Month", "last 12 months", "the 12 months before", 12, 1},
	{"year", "Year", "last 5 years", "the 5 years before", 5, 1},
}

// analyticsSpanOf is the span of a name; day for any other text.
func analyticsSpanOf(by string) analyticsSpan {
	for _, s := range analyticsSpans {
		if s.By == by {
			return s
		}
	}
	return analyticsSpans[0]
}

// edges are the first days of the N buckets before, of the N buckets shown and of the next one. A day is held as
// its date at midnight UTC, so a zone's clock change can neither move an edge nor lose an hour.
func (s analyticsSpan) edges(today time.Time) []time.Time {
	y, m, d := today.Date()
	out := make([]time.Time, 0, 2*s.N+1)
	for i := 1 - 2*s.N; i <= 1; i++ {
		e := time.Date(y, m, d+i, 0, 0, 0, 0, time.UTC)
		switch s.By {
		case "week":
			e = time.Date(y, m, d-(int(today.Weekday())+6)%7+7*i, 0, 0, 0, 0, time.UTC)
		case "month":
			e = time.Date(y, m+time.Month(i), 1, 0, 0, 0, 0, time.UTC)
		case "year":
			e = time.Date(y+i, 1, 1, 0, 0, 0, 0, time.UTC)
		}
		out = append(out, e)
	}
	return out
}

// names are a bucket's short and full name.
func (s analyticsSpan) names(e time.Time) (short, full string) {
	y, m, d := e.Date()
	date := fmt.Sprintf("%s %d %s %d", e.Weekday(), d, m, y)
	switch s.By {
	case "week":
		return fmt.Sprintf("%d %s", d, m.String()[:3]), "Week from " + date
	case "month":
		return m.String()[:3], fmt.Sprintf("%s %d", m, y)
	case "year":
		return strconv.Itoa(y), strconv.Itoa(y)
	}
	return fmt.Sprintf("%d %s", d, m.String()[:3]), date
}

// analyticsDay is the date of a time in the page's zone, at midnight UTC.
func analyticsDay(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// analyticsRepos are the repositories that have rows, by lower case, as the newest row spells them.
func analyticsRepos(rows []ReviewTally) map[string]string {
	names, at := map[string]string{}, map[string]int64{}
	for _, r := range rows {
		k := strings.ToLower(r.Repo)
		if _, ok := names[k]; !ok || r.At > at[k] || r.At == at[k] && r.Repo < names[k] {
			names[k], at[k] = r.Repo, r.At
		}
	}
	return names
}

// analyticsPull is one pull request over all its reviews.
type analyticsPull struct {
	repo, author string
	auto, broken bool
	at           int64 // its first review that could be read and had a catalog; 0 for none
}

// analyticsRepoCount is one repository in the period.
type analyticsRepoCount struct {
	n, reviewed     int
	catalog, unread bool
	codes           map[string]int
}

// analyticsPage counts the rows. people false leaves out everything about a person.
func analyticsPage(rows []ReviewTally, f AnalyticsFilter, people bool, now time.Time, loc *time.Location) *AnalyticsPage {
	span := analyticsSpanOf(f.By)
	edges := span.edges(analyticsDay(now, loc))
	// slot is a time's bucket: 0 to N-1 is shown, below 0 is the period before.
	slot := func(sec int64) (int, bool) {
		day := analyticsDay(time.Unix(sec, 0), loc)
		i := sort.Search(len(edges), func(i int) bool { return edges[i].After(day) }) - 1
		return i - span.N, i >= 0 && i < 2*span.N
	}
	p := &AnalyticsPage{Filter: f, Range: span.Range, Zone: loc.String(), Empty: len(rows) == 0, ShowPeople: people}

	names := analyticsRepos(rows)
	scope := make([]ReviewTally, 0, len(rows))
	for _, r := range rows {
		if f.Repo == "" || strings.EqualFold(r.Repo, f.Repo) {
			scope = append(scope, r)
		}
	}
	sort.Slice(scope, func(i, j int) bool {
		if scope[i].At != scope[j].At {
			return scope[i].At < scope[j].At
		}
		return scope[i].ID < scope[j].ID
	})

	// Earliest first, so the first row of a key is the one that dates it.
	type violation struct {
		pull *analyticsPull
		row  *ReviewTally
		code string
	}
	type key struct{ pull, code, path string }
	var found []violation
	var oldest int64
	seen, pulls, repos := map[key]bool{}, map[string]*analyticsPull{}, map[string]*analyticsRepoCount{}
	for i := range scope {
		r := &scope[i]
		ref, repo := prRefKey(r.Repo, r.Number), strings.ToLower(r.Repo)
		pr, rc := pulls[ref], repos[repo]
		if pr == nil {
			pr = &analyticsPull{repo: repo}
			pulls[ref] = pr
		}
		if rc == nil {
			rc = &analyticsRepoCount{codes: map[string]int{}}
			repos[repo] = rc
		}
		pr.auto = pr.auto || r.Auto
		if pr.author == "" {
			pr.author = r.Author
		}
		switch {
		case r.Unread:
			rc.unread = true
		case r.Catalog:
			rc.catalog = true
			if pr.at == 0 {
				pr.at = r.At
			}
			if oldest == 0 {
				oldest = r.At
			}
		}
		for _, x := range r.Findings {
			if k := (key{ref, x.Code, x.Path}); !seen[k] {
				seen[k], pr.broken = true, true
				found = append(found, violation{pr, r, x.Code})
			}
		}
	}

	for _, pr := range pulls {
		if i, ok := slot(pr.at); ok && i >= 0 {
			p.Reviewed++
			repos[pr.repo].reviewed++
			if !pr.broken {
				p.Clean++
			}
		}
	}
	p.CleanShare = "–"
	if p.Reviewed > 0 {
		p.CleanShare = analyticsShare(p.Clean, p.Reviewed)
	}

	before, buckets := 0, make([]int, span.N)
	codes, cells := map[string]int{}, map[string][]int{}
	who, whoCodes, logins := map[string]int{}, map[string]map[string]int{}, map[string]string{}
	for _, v := range found {
		i, ok := slot(v.row.At)
		if !ok {
			continue
		}
		if i < 0 {
			before++
			continue
		}
		p.Violations++
		buckets[i]++
		codes[v.code]++
		if cells[v.code] == nil {
			cells[v.code] = make([]int, span.N)
		}
		cells[v.code][i]++
		repos[v.pull.repo].n++
		repos[v.pull.repo].codes[v.code]++
		if !people {
			continue
		}
		// Another review of the pull request may know the author, but not once this row's is given up: that is
		// how a name older than the retention stays away.
		login := v.row.Author
		if login == "" && !v.row.NoAuthor {
			login = v.pull.author
		}
		k := strings.ToLower(login)
		switch {
		case v.pull.auto:
			k = analyticsAuto
		case k == "":
			k = analyticsNoAuthor
		case logins[k] == "":
			logins[k] = login
		}
		who[k]++
		if whoCodes[k] == nil {
			whoCodes[k] = map[string]int{}
		}
		whoCodes[k][v.code]++
	}
	p.PolicyCount = len(codes)

	// The period before is whole when reviews were already counted at its first midnight.
	y, m, d := edges[0].Date()
	full := oldest > 0 && oldest <= time.Date(y, m, d, 0, 0, 0, 0, loc).Unix()
	p.Delta, p.DeltaKind = analyticsDelta(p.Violations, before, full, span.Before)

	p.trend(span, edges[span.N:], buckets)
	p.repoCards(repos, names)
	ranked := analyticsRank(codes)
	for _, c := range ranked[:min(analyticsTop, len(ranked))] {
		p.Policies = append(p.Policies, analyticsBar(c, codes[c], codes[ranked[0]], p.Violations, "all violations"))
	}
	devs := analyticsRank(who)
	for i, k := range devs {
		top := analyticsRank(whoCodes[k])[0]
		b := analyticsBar(logins[k], who[k], who[devs[0]], p.Violations, "all violations")
		b.Note = fmt.Sprintf("most often %s (%s)", top, thousands(whoCodes[k][top]))
		switch k {
		case analyticsAuto:
			b.Label = "Opened by GAOS or a bot"
		case analyticsNoAuthor:
			b.Label = "Author not recorded"
		}
		if i < analyticsTop {
			p.People = append(p.People, b)
		} else {
			p.MorePeople = append(p.MorePeople, b)
		}
	}
	p.heat(ranked, codes, cells)
	return p
}

func (p *AnalyticsPage) trend(span analyticsSpan, edges []time.Time, buckets []int) {
	top := 0
	for i, n := range buckets {
		if n >= buckets[top] {
			top = i
		}
	}
	p.TrendTop = analyticsScale(buckets[top])
	for i, n := range buckets {
		c := AnalyticsColumn{N: n, Height: pctStyle("height", 100*float64(n)/float64(p.TrendTop)),
			Mark: p.Violations > 0 && (i == top || i == len(buckets)-1)}
		c.Label, c.Full = span.names(edges[i])
		if (len(buckets)-1-i)%span.Step != 0 {
			c.Label = ""
		}
		p.Trend = append(p.Trend, c)
		p.Heat.Cols = append(p.Heat.Cols, AnalyticsColumn{Label: c.Label, Full: c.Full})
	}
}

func (p *AnalyticsPage) repoCards(repos map[string]*analyticsRepoCount, names map[string]string) {
	totals, largest := map[string]int{}, 0
	for k, rc := range repos {
		totals[k] = rc.n
		for _, n := range rc.codes {
			largest = max(largest, n)
		}
	}
	for _, k := range analyticsRank(totals) {
		rc := repos[k]
		card := AnalyticsRepo{Name: names[k], N: rc.n, Reviewed: rc.reviewed}
		ranked := analyticsRank(rc.codes)
		card.More = max(0, len(ranked)-analyticsRepoTop)
		for _, c := range ranked[:len(ranked)-card.More] {
			card.Bars = append(card.Bars, analyticsBar(c, rc.codes[c], largest, rc.n, "this repository's violations"))
		}
		switch {
		case rc.n > 0:
		case !rc.catalog && rc.unread:
			card.Note = "Its reviews can no longer be read, so nothing is counted"
		case !rc.catalog:
			card.Note = "Reviewed without a policy catalog, so nothing is counted"
		case rc.reviewed == 0:
			card.Note = "No pull request reviewed in this period"
		default:
			card.Note = fmt.Sprintf("No violation in %s reviewed pull request%s", thousands(rc.reviewed), pluralS(rc.reviewed))
		}
		p.RepoCards = append(p.RepoCards, card)
	}
}

func (p *AnalyticsPage) heat(ranked []string, codes map[string]int, cells map[string][]int) {
	for _, row := range cells {
		p.Heat.Largest = max(p.Heat.Largest, slices.Max(row))
	}
	if !p.Filter.AllCodes {
		p.Heat.Hidden = max(0, len(ranked)-analyticsHeatRows)
	}
	for _, c := range ranked[:len(ranked)-p.Heat.Hidden] {
		row := AnalyticsHeatRow{Code: c, N: codes[c]}
		for _, n := range cells[c] {
			// Fifths of the largest cell, rounded up.
			row.Cells = append(row.Cells, AnalyticsCell{N: n, Level: (5*n + p.Heat.Largest - 1) / p.Heat.Largest})
		}
		p.Heat.Rows = append(p.Heat.Rows, row)
	}
}

func analyticsBar(key string, n, largest, total int, of string) AnalyticsBar {
	return AnalyticsBar{Key: key, N: n, Share: analyticsShare(n, total) + " of " + of,
		Width: pctStyle("width", 100*float64(n)/float64(largest))}
}

// analyticsRank is the keys of a count, the largest first and equal ones by name.
func analyticsRank(count map[string]int) []string {
	keys := make([]string, 0, len(count))
	for k := range count {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if count[keys[i]] != count[keys[j]] {
			return count[keys[i]] > count[keys[j]]
		}
		return keys[i] < keys[j]
	})
	return keys
}

// analyticsShare is a percentage that says 0% and 100% only when they are exact. total is not 0.
func analyticsShare(n, total int) string {
	switch pct := (200*n + total) / (2 * total); {
	case pct == 0 && n > 0:
		return "<1%"
	case pct == 100 && n < total:
		return ">99%"
	default:
		return thousands(pct) + "%"
	}
}

func analyticsDelta(n, before int, full bool, period string) (text, kind string) {
	if !full || before == 0 {
		return analyticsNoBefore, "none"
	}
	switch {
	case n > before:
		return analyticsShare(n-before, before) + " more than " + period, "up"
	case n < before:
		return analyticsShare(before-n, before) + " fewer than " + period, "down"
	}
	return "the same as " + period, "same"
}

// analyticsScale is the round number at or above n, at least 1.
func analyticsScale(n int) int {
	for pow := 1; ; pow *= 10 {
		for _, m := range []int{1, 2, 3, 4, 5, 6, 8, 10} {
			if m*pow >= n {
				return m * pow
			}
		}
	}
}
