package main

import (
	"context"
	"fmt"
	"regexp"
)

// The QA tools' create-only door (design §4.12, D-072, BR-51, BR-53, BR-54).
//
// The QA tools may CREATE a case, never change one: GAOS owns the planning half
// of every case that exists. A case that names an epic GAOS has not seen makes
// the epic and no card: a card needs a repository (D-167, amends BR-54).

// ReasonQaEpicAdded is the BlockReason of a card an epic made before D-167. The
// start cancels the ones that never ran (norepo.go).
const ReasonQaEpicAdded = "added by the QA catalog; plan its design and review before unblocking"

// qaDeferredNoRepository is why a new epic made no card.
const qaDeferredNoRepository = "no-repository"

var qaCaseInfix = regexp.MustCompile(`^TC-([A-Z]+)-[0-9]{3}$`)

// cleanQaText makes one QA-supplied string one plain line. The seed does the
// same (seed.go); these strings reach the pages and the graph.
func cleanQaText(s string) string { return cleanSeedText(s) }

func (s *MemStore) QaCreate(ctx context.Context, productID string, in QaCreateIn) (QaCreateOut, Result, error) {
	if len(in.Cases) > qaMaxItems {
		return QaCreateOut{}, Result{}, reject(fmt.Sprintf("A batch holds at most %d cases.", qaMaxItems))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.masterPtr(productID)
	if m == nil {
		return QaCreateOut{}, Result{}, ErrNotFound
	}
	out := QaCreateOut{Rejected: []QaReject{}}
	book := s.qaBook(productID)
	var changed []QaCase

	// The epics array is read only for a code that does not exist yet.
	entry := map[string]QaEpic{}
	for _, e := range in.Epics {
		if _, dup := entry[e.Code]; !dup {
			entry[e.Code] = e
		}
	}
	known := map[string]bool{}
	for _, e := range m.Qa.Epics {
		known[e.Code] = true
	}
	var newEpics []QaEpic
	storyOfModule := func(key string) string {
		for _, md := range m.Qa.Modules {
			if md.Key == key {
				return md.Story
			}
		}
		return ""
	}

	for _, c := range in.Cases {
		c.ProductID = productID
		c.Scenario = cleanQaText(c.Scenario)
		reject := func(why string) { out.Rejected = append(out.Rejected, QaReject{CaseID: c.CaseID, Reason: why}) }
		switch {
		case c.Decision != DecisionPlanned || c.Reason != "":
			reject("decision-not-allowed")
			continue
		case c.Result != "" || c.RunAt != 0 || c.RunRef != "":
			reject("use-results")
			continue
		}
		if why := validatePlanning(c); why != "" {
			reject(why)
			continue
		}
		if mm := qaCaseInfix.FindStringSubmatch(c.CaseID); mm == nil || mm[1] != c.Epic {
			reject("bad-case-epic")
			continue
		}
		if c.Implemented || c.Spec != "" {
			if validateSpec(c.Spec) != "" || (c.Spec != "" && !c.Implemented) {
				reject("bad-spec")
				continue
			}
		}
		if have, exists := book[c.CaseID]; exists {
			if samePlanning(have, c) {
				out.Unchanged++
			} else {
				reject("exists-differs")
			}
			continue
		}
		if len(book) >= qaMaxCases {
			reject("case-limit")
			continue
		}
		if !known[c.Epic] {
			if len(newEpics) >= qaMaxNewEpicsPerRequest || len(m.Qa.Epics)+len(newEpics) >= qaMaxEpics {
				reject("epic-limit")
				continue
			}
			e, given := entry[c.Epic]
			if !given {
				e = QaEpic{Code: c.Epic, Title: c.Epic}
			}
			e.Code, e.Task, e.Story = c.Epic, "", ""
			e.Title, e.Service, e.Source = cleanQaText(e.Title), cleanQaText(e.Service), cleanQaText(e.Source)
			if why := validateEpic(e); why != "" {
				reject("bad-epic")
				continue
			}
			e.Story = storyOfModule(e.Module)
			newEpics = append(newEpics, e)
			known[c.Epic] = true
		}
		next := c.clone()
		next.Status, next.Result, next.RunAt, next.RunRef = "", "", 0, ""
		m.Qa.CatHead++
		next.CatRev = m.Qa.CatHead
		book[next.CaseID] = next
		changed = append(changed, next.clone())
		out.Created++
	}

	m.Qa.Epics = append(m.Qa.Epics, newEpics...)
	if out.EpicsAdded = len(newEpics); out.EpicsAdded > 0 {
		out.CardsDeferred = qaDeferredNoRepository
		if s.replayAtSeq != liveMode {
			out.CardsDeferred = "replay"
		}
	}
	out.CatHead = m.Qa.CatHead

	if out.Created+out.EpicsAdded == 0 {
		return out, Result{}, nil
	}
	head := s.emit(RecordUpdated, productID, qaEventText(s.productName(productID), "QA cases created",
		fmt.Sprintf("%d created", out.Created), fmt.Sprintf("%d unchanged", out.Unchanged),
		fmt.Sprintf("%d epics", out.EpicsAdded), fmt.Sprintf("%d rejected", len(out.Rejected))), KindInfo, EventPayload{})
	return out, s.qaResult(m, "QA cases created.", changed, head), nil
}
