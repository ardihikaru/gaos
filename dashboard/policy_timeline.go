package main

// The journey of a policy card (docs/designs/policy-timeline-and-deploy.md): when it entered the
// backlog, when the worker took it, when each pull request opened and merged, when the docs app deploy
// was triggered and finished, and when the card closed. It is read from the card's events, never stored.
// A step is a TaskMoved step note whose text is one of a closed set of phrases (no name, no note, no
// secret). A card from before the phrases existed degrades to its status transitions.

import (
	"context"
	"regexp"
	"strconv"
	"strings"
)

// TimelineStep is one row of the journey.
type TimelineStep struct {
	At     int64  `json:"at"`
	Kind   string `json:"kind"` // backlog claimed pr-opened pr-merged deploy-start deploy-done done failed status
	Label  string `json:"label"`
	Status string `json:"status"` // the card's status at that moment
	Column string `json:"column"` // its board column (backlog ready working review done ...)
	Detail string `json:"detail,omitempty"`
	// Repo and Number name a step's pull request; Number is 0 when the repository had the change already.
	Repo   string `json:"-"`
	Number int    `json:"-"`
}

// apiMilestones are the unix times a poller can wait on; 0 means not yet.
type apiMilestones struct {
	MergedAt        int64 `json:"mergedAt"`
	DeployStartedAt int64 `json:"deployStartedAt"`
	DeployedAt      int64 `json:"deployedAt"`
	DoneAt          int64 `json:"doneAt"`
}

var (
	rePTLOpened  = regexp.MustCompile(`^PR (\S{1,120}) #(\d{1,9}) dibuka$`)
	rePTLMerged  = regexp.MustCompile(`^PR (\S{1,120}) #(\d{1,9}) ter-merge$`)
	rePTLDeploy  = regexp.MustCompile(`^deploy selesai(?: \(([0-9a-f]{7})\))?$`)
	rePTLFailed  = regexp.MustCompile(`^gagal \(([a-z-]{1,40})\)$`)
	rePTLApplied = regexp.MustCompile(`^(\S{1,120}) already applied$`)
)

func columnName(status string) string { return strings.ToLower(columnOf(status)) }

// policyStep reads one step note. ok is false for any other text.
func policyStep(text string) (kind, label, detail string, ok bool) {
	switch {
	case text == "diklaim worker":
		return "claimed", "Diklaim worker", "", true
	case text == "deploy docs app dipicu":
		return "deploy-start", "Deploy docs app dipicu", "", true
	case text == "selesai":
		return "done", "Selesai", "", true
	}
	if m := rePTLOpened.FindStringSubmatch(text); m != nil {
		return "pr-opened", "PR " + m[1] + " #" + m[2] + " dibuka", "", true
	}
	if m := rePTLMerged.FindStringSubmatch(text); m != nil {
		return "pr-merged", "PR " + m[1] + " #" + m[2] + " ter-merge", "", true
	}
	if m := rePTLDeploy.FindStringSubmatch(text); m != nil {
		d := ""
		if m[1] != "" {
			d = "build " + m[1]
		}
		return "deploy-done", "Deploy selesai", d, true
	}
	if m := rePTLFailed.FindStringSubmatch(text); m != nil {
		return "failed", "Gagal", m[1], true
	}
	return "", "", "", false
}

// buildPolicyTimeline folds one card's events into its steps. t is the card now; evs its events in order.
func buildPolicyTimeline(t TaskRecord, evs []Event) []TimelineStep {
	var steps []TimelineStep
	seen := map[string]bool{}
	merged := map[string]bool{}
	add := func(st TimelineStep) {
		if seen[st.Label] {
			return
		}
		seen[st.Label] = true
		st.Column = columnName(st.Status)
		steps = append(steps, st)
	}
	var moves []TimelineStep
	structured := false
	for _, e := range evs {
		switch e.Type {
		case TaskPlanned:
			add(TimelineStep{At: e.At, Kind: "backlog", Label: "Masuk backlog", Status: StatusPending})
		case TaskMoved:
			if e.Payload.Rule == rulePolicySync+":step" {
				if k, l, d, ok := policyStep(e.Payload.Reason); ok {
					structured = true
					if k == "pr-merged" {
						merged[strings.Fields(strings.TrimPrefix(l, "PR "))[0]] = true
					}
					st := TimelineStep{At: e.At, Kind: k, Label: l, Status: e.Payload.To, Detail: d}
					if k == "pr-opened" || k == "pr-merged" {
						f := strings.Fields(l) // PR owner/repo #n ...
						st.Repo = f[1]
						st.Number, _ = strconv.Atoi(strings.TrimPrefix(f[2], "#"))
					}
					add(st)
				} else if m := rePTLApplied.FindStringSubmatch(e.Payload.Reason); m != nil && !merged[m[1]] {
					merged[m[1]] = true
					add(TimelineStep{At: e.At, Kind: "pr-merged", Label: "PR " + m[1] + " sudah diterapkan", Status: e.Payload.To, Repo: m[1]})
				}
				continue
			}
			if e.Payload.To != "" && !strings.HasSuffix(e.Payload.Rule, ":result") {
				moves = append(moves, TimelineStep{At: e.At, Kind: "status", Label: "Status: " + e.Payload.To, Status: e.Payload.To})
			}
		}
	}
	// A card from before the closed phrases: show what the board knew, its status transitions.
	hasWork := false
	for _, st := range steps {
		if st.Kind != "backlog" {
			hasWork = true
		}
	}
	if !structured || !hasWork {
		prev := ""
		for _, m := range moves {
			if m.Status == prev {
				continue
			}
			prev = m.Status
			add(m)
		}
	}
	if len(steps) == 0 && t.ID != "" {
		add(TimelineStep{At: 0, Kind: "backlog", Label: "Masuk backlog", Status: StatusPending})
	}
	return steps
}

// milestonesOf reads the four times off the steps.
func milestonesOf(steps []TimelineStep) apiMilestones {
	var m apiMilestones
	n := 0
	for _, st := range steps {
		switch {
		case st.Kind == "pr-merged":
			n++
			if n >= 2 {
				m.MergedAt = st.At
			}
		case st.Kind == "deploy-start" && m.DeployStartedAt == 0:
			m.DeployStartedAt = st.At
		case st.Kind == "deploy-done" && m.DeployedAt == 0:
			m.DeployedAt = st.At
		}
		if (st.Kind == "done" || st.Status == StatusDone) && m.DoneAt == 0 {
			m.DoneAt = st.At
		}
	}
	return m
}

// PolicyTimeline is the Store method: the card's journey, or ErrNotFound.
func (s *MemStore) PolicyTimeline(ctx context.Context, productID, taskID string) ([]TimelineStep, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t := s.cardLocked(productID, taskID)
	if t == nil {
		return nil, ErrNotFound
	}
	return buildPolicyTimeline(*t, s.taskEventsLocked(taskID)), nil
}
