package main

import (
	"math"
	"net/url"
	"strconv"
	"strings"
)

// The label filter and the legend of the Board and the Pull requests page (D-158,
// docs/designs/re-review-labels.md §7): the GitHub labels of ailabels.go and, on the Board, the card labels
// of labels.go.

// cardLabel is one of labels.go as the pages explain it.
type cardLabel struct{ Name, Group, Text string }

// cardLabels is every card label but the severity, which has its own filter.
var cardLabels = []cardLabel{
	{LabelPRReviewAuto, "Pull request review", "An agent reviews this pull request"},
	{LabelPRReviewManual, "Pull request review", "A person reviews this pull request"},
	{LabelPRReviewNeedsManual, "Pull request review", "The agent reviewed it, and a person must act"},
	{LabelE2EAutomation, "End-to-end tests", "Writes an end-to-end test"},
	{LabelE2ERun, "End-to-end tests", "Runs end-to-end tests"},
	{LabelUnitTest, "Unit tests", "Writes and runs unit tests"},
	{LabelDefectTriage, "Defect", "A failure to be sorted"},
	{LabelDefectEasy, "Defect", "A defect an agent may fix"},
	{LabelDefectMedium, "Defect", "A defect of medium size"},
	{LabelDefectComplex, "Defect", "A defect for a person"},
	{LabelE2EKindBE, "Repository kind", "The test is for a backend repository"},
	{LabelE2EKindFullstack, "Repository kind", "The test is for a fullstack repository"},
	{LabelSourceAPI, "Where the card came from", "Another program made this card"},
	{LabelSourceBundle, "Where the card came from", "A group of pull requests made this card"},
	{LabelSourcePolicy, "Where the card came from", "Follows a change of a coding policy"},
}

// labelGroup is the group of a label either list has, "" for any other name.
func labelGroup(name string) string {
	for _, l := range aiLabels {
		if l.Name == name {
			return l.Group
		}
	}
	for _, l := range cardLabels {
		if l.Name == name {
			return l.Group
		}
	}
	return ""
}

// ---------------------------------------------------------------- the choice

// labelChoice is the chosen labels in list order, joined by commas (no label has one). A string, so that
// BoardQuery stays comparable.
type labelChoice string

// labelChoiceOf keeps the names the lists have, once each.
func labelChoiceOf(names []string) labelChoice {
	return labelChoice(strings.Join(append(aiLabelNames(names...), normalizeLabels(withoutSeverity(names))...), ","))
}

func (c labelChoice) names() []string {
	if c == "" {
		return nil
	}
	return strings.Split(string(c), ",")
}

// offered drops the card labels that are not in cards; the GitHub ones are always offered.
func (c labelChoice) offered(cards []string) labelChoice {
	var keep []string
	for _, n := range c.names() {
		if _, ok := aiLabelOf(n); ok || hasLabel(cards, n) {
			keep = append(keep, n)
		}
	}
	return labelChoiceOf(keep)
}

func (c labelChoice) without(name string) labelChoice {
	var keep []string
	for _, n := range c.names() {
		if n != name {
			keep = append(keep, n)
		}
	}
	return labelChoiceOf(keep)
}

// param is the choice in a fragment address, where an empty label= clears it.
func (c labelChoice) param() string {
	if c == "" {
		return "label="
	}
	return url.Values{"label": c.names()}.Encode()
}

// ---------------------------------------------------------------- the rule

// labelRule filters by a choice and counts while it does: labels of one group, any of them; different
// groups, all of them.
type labelRule struct {
	chosen map[string][]string // group -> its chosen labels
	n      map[string]int      // label -> what has it and matches the choices of the other groups
}

func newLabelRule(c labelChoice) *labelRule {
	r := &labelRule{chosen: map[string][]string{}, n: map[string]int{}}
	for _, name := range c.names() {
		g := labelGroup(name)
		r.chosen[g] = append(r.chosen[g], name)
	}
	return r
}

// take reports whether something with these labels matches, and counts it. It is asked once for everything
// that matches the page's other filters.
func (r *labelRule) take(lists ...[]string) bool {
	var labels []string
	for _, l := range lists {
		labels = append(labels, l...)
	}
	missed, group := 0, ""
	for g, want := range r.chosen {
		hit := false
		for _, w := range want {
			hit = hit || hasLabel(labels, w)
		}
		if !hit {
			missed, group = missed+1, g
		}
	}
	for _, l := range labels {
		// A label counts when no other group refuses: nothing was missed, or only its own group was.
		if missed == 0 || (missed == 1 && labelGroup(l) == group) {
			r.n[l]++
		}
	}
	return missed == 0
}

// ---------------------------------------------------------------- the chips

// LabelChip is one GitHub label in its colour.
type LabelChip struct {
	Name  string `json:"name"`
	Color string `json:"color"` // six hex digits
	Ink   string `json:"ink"`   // the text on it: ffffff or 000000
}

type LabelChips []LabelChip

// labelChipsShown is how many chips a row or a card shows before "+n".
const labelChipsShown = 3

func labelChips(names []string) LabelChips {
	var out LabelChips
	for _, l := range aiLabels {
		if containsFold(names, l.Name) {
			out = append(out, LabelChip{Name: l.Name, Color: l.Color, Ink: inkOn(l.Color)})
		}
	}
	return out
}

func (c LabelChips) First() LabelChips { return c[:min(len(c), labelChipsShown)] }

// Rest names the chips First leaves out.
func (c LabelChips) Rest() (names []string) {
	for _, l := range c[len(c.First()):] {
		names = append(names, l.Name)
	}
	return names
}

func (c LabelChips) RestText() string { return strings.Join(c.Rest(), ", ") }

// inkOn is the text colour on a label's colour: white where it reaches 4.5:1 (WCAG AA), else black, which
// then does. The chip is filled, so this holds in both themes.
func inkOn(color string) string {
	if 1.05/(luminance(color)+0.05) >= 4.5 {
		return "ffffff"
	}
	return "000000"
}

// luminance is the relative luminance WCAG defines for an sRGB colour of six hex digits.
func luminance(color string) float64 {
	v, _ := strconv.ParseUint(color, 16, 32)
	lin := func(shift uint) float64 {
		c := float64(v>>shift&0xff) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(16) + 0.7152*lin(8) + 0.0722*lin(0)
}

// ---------------------------------------------------------------- what the templates print

// LabelOpt is one line of the checklist.
type LabelOpt struct {
	Name  string
	Chip  LabelChips // the GitHub label; empty for a card label
	Count int
	On    bool
}

type LabelOptGroup struct {
	Name string
	Opts []LabelOpt
}

// LabelChosen is a chosen label beside the filter, and the addresses of the view without it.
type LabelChosen struct {
	Name      string
	Chip      LabelChips
	Get, Href string
}

type LabelFilter struct {
	Groups []LabelOptGroup
	Chosen []LabelChosen
	OOB    bool
}

// newLabelFilter offers the GitHub labels and the given card labels. without answers the fragment and the
// page address of the view with another choice.
func newLabelFilter(c labelChoice, cards []string, n map[string]int, without func(labelChoice) (get, href string)) LabelFilter {
	var f LabelFilter
	add := func(group, name string) {
		if len(f.Groups) == 0 || f.Groups[len(f.Groups)-1].Name != group {
			f.Groups = append(f.Groups, LabelOptGroup{Name: group})
		}
		g := &f.Groups[len(f.Groups)-1]
		g.Opts = append(g.Opts, LabelOpt{Name: name, Chip: labelChips([]string{name}), Count: n[name], On: hasLabel(c.names(), name)})
	}
	for _, l := range aiLabels {
		add(l.Group, l.Name)
	}
	for _, l := range cardLabels {
		if hasLabel(cards, l.Name) {
			add(l.Group, l.Name)
		}
	}
	for _, name := range c.names() {
		get, href := without(c.without(name))
		f.Chosen = append(f.Chosen, LabelChosen{Name: name, Chip: labelChips([]string{name}), Get: get, Href: href})
	}
	return f
}

// LegendLine explains one label. By is empty for a card label.
type LegendLine struct {
	Name, Text, By string
	Chip           LabelChips
	Developer      bool
}

type LegendGroup struct {
	Name  string
	Lines []LegendLine
}

// LabelLegend is "What the labels mean". Cards is empty on the Pull requests page.
type LabelLegend struct{ GitHub, Cards []LegendGroup }

func legendAdd(out []LegendGroup, group string, l LegendLine) []LegendGroup {
	if len(out) == 0 || out[len(out)-1].Name != group {
		out = append(out, LegendGroup{Name: group})
	}
	g := &out[len(out)-1]
	g.Lines = append(g.Lines, l)
	return out
}

func aiLegend() (out []LegendGroup) {
	for _, l := range aiLabels {
		by := "Added by GAOS"
		if l.Developer {
			by = "Added by a developer"
		}
		out = legendAdd(out, l.Group, LegendLine{Name: l.Name, Text: l.Text, By: by, Chip: labelChips([]string{l.Name}), Developer: l.Developer})
	}
	return out
}

func cardLegend() (out []LegendGroup) {
	for _, l := range cardLabels {
		out = legendAdd(out, l.Group, LegendLine{Name: l.Name, Text: l.Text})
	}
	return out
}

// ---------------------------------------------------------------- the labels of a row and a card

// fixRowLabels are the labels GAOS put on a fix pull request; none are stored for it, and GitLab gets none.
func fixRowLabels(fx FixPR, d Defect) []string {
	if owner, repo, ok := ghOwnerRepo(fx.Repo); !ok || forgeOf(owner, repo) != forgeGitHub {
		return nil
	}
	if d.Kind == DefectKindUnit {
		return aiLabelNames(LabelAIAssisted, LabelAIUnitTestWorker)
	}
	return aiLabelNames(LabelAIAssisted)
}

// cardPRLabelsLocked are the labels of the pull request a card is about, or, for a repository card, of the
// one it opened. row answers the product's stored row. Caller holds s.mu.
func (s *MemStore) cardPRLabelsLocked(t *TaskRecord, row func(ref string) (PullRequest, bool)) []string {
	ref := s.cardPRRefLocked(t)
	if ref == "" {
		return nil
	}
	r, _ := row(ref)
	return r.Labels
}

// cardPRRefLocked is that pull request, lower-cased owner/repo#n; "" for none. Caller holds s.mu.
func (s *MemStore) cardPRRefLocked(t *TaskRecord) string {
	if ref := prCardRef(t); ref != "" {
		return ref
	}
	if _, e, ok := s.repositoryEntryLocked(*t); ok && e.PR != nil && e.PR.Number > 0 {
		return prRefKey(e.Repository, e.PR.Number)
	}
	return ""
}

// roundsOf is, per pull request, the review rounds that have a card.
func roundsOf(cards []TaskRecord) map[string]map[int]bool {
	out := map[string]map[int]bool{}
	for i := range cards {
		if round, ok := reviewRound(&cards[i]); ok {
			ref := prCardRef(&cards[i])
			if out[ref] == nil {
				out[ref] = map[int]bool{}
			}
			out[ref][round] = true
		}
	}
	return out
}
