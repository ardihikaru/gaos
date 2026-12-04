package main

// Third-party platforms bound to a product (D-104, D-118, docs/designs/task-tracker-contract.md
// §5). The only kind is "task-tracker". A product holds at most one binding of a kind; an enabled
// binding names a deployer-installed profile (tasktracker.go), and no two enabled bindings share a
// (profile, product code) pair.

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// ThirdPartyLink is one binding.
type ThirdPartyLink struct {
	Kind        string `json:"kind"`
	Enabled     bool   `json:"enabled"`
	Connection  string `json:"connection,omitempty"` // a profile name under GAOS_TRACKERS_DIR
	ProductCode string `json:"productCode"`
}

// ThirdPartyTaskTracker is the task-tracker kind.
const ThirdPartyTaskTracker = "task-tracker"

// thirdPartyKinds is the closed set of kinds.
var thirdPartyKinds = map[string]bool{ThirdPartyTaskTracker: true}

// thirdPartyCodePattern is a platform's product code.
var thirdPartyCodePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)

// ErrConflict is a write another record already holds (D-118: a second enabled binding of a pair).
var ErrConflict = errors.New("conflict")

// thirdPartyOf is the product's binding of a kind.
func thirdPartyOf(m Master, kind string) (ThirdPartyLink, bool) {
	for _, l := range m.ThirdParty {
		if l.Kind == kind {
			return l, true
		}
	}
	return ThirdPartyLink{}, false
}

// SetThirdParty validates and saves one binding and writes ThirdPartyConfigured.
func (s *MemStore) SetThirdParty(ctx context.Context, productID string, link ThirdPartyLink, actor string) (Result, error) {
	link.Kind = strings.TrimSpace(link.Kind)
	link.ProductCode = strings.TrimSpace(link.ProductCode)
	link.Connection = strings.TrimSpace(link.Connection)
	if !thirdPartyKinds[link.Kind] {
		return Result{}, reject("the kind is task-tracker")
	}
	if link.Enabled && !trProfileName.MatchString(link.Connection) {
		return Result{}, reject("the connection name is 1 to 32 of a-z 0-9 - and starts with a letter or a digit")
	}
	if !thirdPartyCodePattern.MatchString(link.ProductCode) {
		return Result{}, reject("the product code is 1 to 32 of A-Z a-z 0-9 _ - and starts with a letter or a digit")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.masterPtr(productID)
	if m == nil {
		return Result{}, ErrNotFound
	}
	if link.Enabled {
		for i := range s.masters {
			o := &s.masters[i]
			if o.ID == productID {
				continue
			}
			if l, ok := thirdPartyOf(*o, link.Kind); ok && l.Enabled && l.Connection == link.Connection &&
				strings.EqualFold(l.ProductCode, link.ProductCode) {
				return Result{}, fmt.Errorf("%w: product %s already binds %s on connection %s", ErrConflict, o.ID, l.ProductCode, l.Connection)
			}
		}
	}
	var out []ThirdPartyLink
	for _, l := range m.ThirdParty {
		if l.Kind != link.Kind && thirdPartyKinds[l.Kind] {
			out = append(out, l)
		}
	}
	out = append(out, link)
	sort.Slice(out, func(i, j int) bool { return out[i].Kind < out[j].Kind })
	m.ThirdParty = out
	alias := actorAlias(actor)
	p := EventPayload{Actor: alias, Rule: "third-party-config",
		Reason: fmt.Sprintf("kind=%s enabled=%t connection=%s code=%s", link.Kind, link.Enabled, link.Connection, link.ProductCode)}
	ev := s.emit(ThirdPartyConfigured, productID, s.productName(productID)+": "+link.Kind+" binding saved by "+alias, KindInfo, p)
	c := m.Clone()
	toast := "Task-tracker binding saved."
	if !link.Enabled {
		toast = "Task-tracker binding disabled."
	}
	return Result{Master: &c, NewEvents: []Event{ev}, Toast: toast}, nil
}
