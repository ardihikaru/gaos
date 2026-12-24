package main

import "html/template"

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
