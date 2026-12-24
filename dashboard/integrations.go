package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// The back office's Integrations view (D-085, docs/designs/open-source-docs.md
// §3.6): what GAOS is connected to and whether each connection works.
//
// It renders no secret, and its one control is the ai-manager switch (D-133). Every value below is a host, a
// mode, a count, a time or a yes/no built here from configuration GAOS already
// holds; none is a token, a token digest, a credential, a URL's userinfo, path
// or query, a run event's text, or an error ai-manager wrote. It never calls
// ai-manager: the provider list is read from the vendors cache without waiting.

// noStoreView marks the views whose pages must not be cached: the archive
// (archived conversations, D-082), the policy proposals (unfixed problems, D-152), the analytics (people, D-163) and the integrations (topology, D-085). Both
// view routes call it, so the sheet route cannot be the way around it.
func noStoreView(w http.ResponseWriter, view string) {
	if view == "archive" || view == "integrations" || view == "autofix" || view == "prs" || view == "proposals" || view == "traffic" || view == "contacts" || view == "analytics" || view == "notifications" {
		w.Header().Set("Cache-Control", "no-store")
	}
}

var hostNamePattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

// urlHost is scheme://host[:port] of an http or https URL, or "" -- never the
// userinfo, path or query. It refuses anything url.Parse could have misread: a
// password holding an unescaped '/' or '@' puts part of the userinfo where the
// host should be, and that host then fails the pattern.
func urlHost(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	h := u.Hostname()
	if h == "" || (net.ParseIP(h) == nil && !hostNamePattern.MatchString(h)) {
		return ""
	}
	if p := u.Port(); p != "" {
		for _, r := range p {
			if r < '0' || r > '9' {
				return ""
			}
		}
		return u.Scheme + "://" + net.JoinHostPort(h, p)
	}
	if strings.Contains(h, ":") { // an IPv6 literal
		return u.Scheme + "://[" + h + "]"
	}
	return u.Scheme + "://" + h
}

func agoAt(at int64, now time.Time) string {
	if at <= 0 {
		return ""
	}
	return relSpan(now.Sub(time.Unix(at, 0))) + " ago"
}

// buildIntegrations fills the Integrations view.
func (s *server) buildIntegrations(ctx context.Context, bo *BOView, admin bool) {
	bo.Title = "Integrations"
	bo.Sub = "What GAOS is connected to, and whether each connection works. No secret is shown."
	now := time.Now()
	p := &IntegrationsPage{}

	products, _ := s.store.Products(ctx)
	name := func(id string) string {
		for _, pr := range products {
			if pr.ID == id {
				return pr.Name
			}
		}
		return id
	}

	// ---- ai-manager ----
	p.AIM.Adapter = s.describeAdapter()
	p.AIM.Runner = runnerMode()
	p.AIM.BootCheck = "not run (no gateway)"
	sw, _ := s.store.AISwitch(ctx)
	p.AIM.On, p.AIM.Rev, p.AIM.ChangedBy = sw.On, sw.Rev, sw.ChangedBy
	p.AIM.ChangedAt = agoAt(sw.ChangedAt, now)
	p.AIM.CanSwitch, p.AIM.BootOff = admin, sw.BootOff
	_, p.AIM.AdminList = autoFixAdminList()
	if a, ok := s.adapter.(*AIMAdapter); ok && a != nil {
		p.AIM.Configured = true
		if a.Router != nil {
			if active, _, err := a.Router.ActiveProfile(ctx, ""); err == nil && active.BaseURL != "" {
				p.AIM.Host = urlHost(active.BaseURL)
			}
		}
		if p.AIM.Host == "" && a.Client != nil {
			p.AIM.Host = urlHost(a.Client.Base)
		}
		if !s.bootChecked.IsZero() {
			p.AIM.BootCheck = "passed at boot, " + relSpan(now.Sub(s.bootChecked)) + " ago"
		} else {
			p.AIM.BootCheck = "passed at boot"
		}
		switch at := s.probedAt.Load(); {
		case at > 0:
			p.AIM.BootCheck = "passed when switched on, " + agoAt(at, now)
		case sw.BootOff:
			p.AIM.BootCheck = "failed at boot; tried again every minute"
		case !sw.On && s.bootChecked.IsZero():
			p.AIM.BootCheck = "not run (switched off)"
		}
		infos, at, busy := a.CachedVendorInfo()
		switch {
		case busy:
			p.AIM.ProviderNote = "a provider check is in flight"
		case infos == nil:
			p.AIM.ProviderNote = "not asked since boot — a product's AI vendors tab asks"
		default:
			for _, in := range infos {
				st := "not available"
				if in.Available {
					st = "available"
				}
				p.AIM.Providers = append(p.AIM.Providers, in.Name+" ("+st+")")
			}
			p.AIM.ProviderNote = "as of " + relSpan(now.Sub(at)) + " ago"
		}
	}

	// ---- the event scan: last turn, last delivery, given up ----
	// Store.Events carries no payloads, so this reads only what GAOS itself
	// wrote: the type, the product, the time, and a delivery's own sentence
	// ("QA tool answer: attempt 2 retry"). gave-up is terminal for an item --
	// the worker never tries it again -- so counting those events counts the
	// items whose decision never reached the QA tools.
	if evs, err := s.store.Events(ctx); err == nil {
		for i := len(evs) - 1; i >= 0; i-- {
			e := evs[i]
			switch e.Type {
			case RunStarted, RunExited:
				if p.AIM.LastTurn == "" {
					p.AIM.LastTurn = strings.Join(nonEmpty(string(e.Type), name(e.DeskID), agoAt(e.At, now)), " · ")
				}
			case ExternalAnswerDelivery:
				if strings.HasSuffix(e.Text, " "+DeliveryGaveUp) {
					p.QA.GaveUp++
					if e.At >= now.Add(-24*time.Hour).Unix() {
						p.QA.GaveUpRecent++
					}
				}
				if p.QA.LastDelivery == "" {
					p.QA.LastDelivery = strings.Join(nonEmpty(agoAt(e.At, now), e.Text), " · ")
				}
			}
		}
	}

	// ---- QA tools ----
	p.QA.OutboundWhy = "GAOS_QA_URL is not set"
	if o := s.qaOut; o != nil {
		if o.why == "" && o.base != nil {
			p.QA.Outbound = true
			p.QA.OutboundHost = o.base.Scheme + "://" + o.base.Host
			p.QA.OutboundWhy = ""
		} else if o.why != "" {
			p.QA.OutboundWhy = o.why
		}
	}
	if pend, err := s.store.ExternalPending(ctx); err == nil {
		p.QA.Pending = len(pend)
		// The newest attempt among the waiting items, with GAOS's own reason
		// (an HTTP status, or "could not be reached" and an address; never a
		// URL path or a body -- qaOutbound.do strips both).
		var last *ExternalItem
		for i := range pend {
			if pend[i].Delivery.Attempts > 0 && (last == nil || pend[i].Delivery.LastAt > last.Delivery.LastAt) {
				last = &pend[i]
			}
		}
		p.QA.Failing = last != nil && last.Delivery.LastError != ""
		if last != nil {
			p.QA.PendingNote = strings.Join(nonEmpty(fmt.Sprintf("item %s", last.ExternalID),
				fmt.Sprintf("attempt %d", last.Delivery.Attempts), agoAt(last.Delivery.LastAt, now), last.Delivery.LastError), " · ")
		}
	}

	// ---- the machine API and its clients ----
	p.API.State = "disabled (" + whyNoToken + ")"
	if c := s.api; c != nil {
		p.API.State = c.Describe()
		p.API.Admin, p.API.QA, p.API.Outbound = c.hasAdmin, c.hasQA, c.hasOut
		p.API.QAProducts = sortedKeys(c.qaProducts)
		if qc := c.qaClient(); qc != nil {
			p.QA.Origin = qc.Origin
		}
		p.API.Autorun = sortedKeys(autorunProducts())
		for _, cl := range c.clients {
			caps := sortedKeys(cl.caps)
			scope := strings.Join(caps, ", ")
			if cl.scope == scopeQA {
				scope = "qa, " + scope
			}
			if cl.caps[CapTasks] {
				p.API.TaskClients++
			}
			p.Clients = append(p.Clients, ClientRow{Name: cl.Name, Kind: cl.Kind, Origin: cl.Origin,
				Scope: scope, Products: sortedKeys(cl.products)})
		}
	}
	if s.brain != nil {
		p.BrainTown = s.brain.Status()
	} else {
		p.BrainTown = s.brainOff
	}
	if s.btConsumer != nil {
		p.BrainTownConsumer = s.btConsumer.Status()
	} else {
		p.BrainTownConsumer = s.btConsumerOff
	}
	p.PR = s.prFlowRow(ctx, products, now)
	p.Tracker = s.trackerRow(ctx, products, now, admin)
	p.AIProfilesKeyReady = s.aiSealer != nil
	p.AIProfilesCanEdit = admin
	if list, err := s.store.AIProfiles(ctx); err == nil {
		for _, ap := range list {
			chainBytes, _ := json.Marshal(ap.Chain)
			p.AIProfiles = append(p.AIProfiles, AIProfileRow{
				ID:          ap.ID,
				Name:        ap.Name,
				Description: ap.Description,
				GatewayType: ap.GatewayType,
				Host:        urlHost(ap.BaseURL),
				AuthType:    ap.AuthType,
				HasAuth:     ap.HasAuth,
				HasAdminKey: ap.HasAdminKey,
				DefaultTier: ap.DefaultTier,
				Chain:       ap.Chain,
				ChainJSON:   string(chainBytes),
				Local:       ap.Local,
				IsDefault:   ap.IsDefault,
				Rev:         ap.Rev,
				ChangedBy:   ap.ChangedBy,
				ChangedAt:   agoAt(ap.ChangedAt, now),
			})
		}
	}
	integChips(p)
	bo.Integrations = p
}

// The chip tones (D-098). Green is working, red is not, amber is working with
// a failure GAOS has seen or a part that is broken.
const (
	toneOK   = "ok"
	toneWarn = "warn"
	toneBad  = "bad"
)

// integChips derives every status chip from the page's own fields. Pure: no
// server, no clock, no I/O. The rules and the reasons for them are in
// docs/designs/integrations-status-chips.md §3.2; every Label is one of the
// closed set chipLabels lists.
func integChips(p *IntegrationsPage) {
	chip := func(label, tone string) StatusChip { return StatusChip{Label: label, Tone: tone} }

	switch {
	case p.AIM.Configured && p.AIM.On:
		p.AIMChip = chip("Connected", toneOK)
	case p.AIM.Configured:
		p.AIMChip = chip("Disabled", toneBad)
	default:
		p.AIMChip = chip("Off", toneBad)
	}

	bt := func(r BrainTownRow) StatusChip {
		switch {
		case r.State == "enabled" && r.Failing:
			return chip("Degraded", toneWarn)
		case r.State == "enabled":
			return chip("Enabled", toneOK)
		case strings.HasPrefix(r.State, "unusable"):
			return chip("Unusable", toneBad)
		}
		return chip("Disabled", toneBad)
	}
	p.BrainTownChip = bt(p.BrainTown)
	p.BrainTownConsumerChip = bt(p.BrainTownConsumer)

	switch {
	case !p.QA.Outbound:
		p.QAChip = chip("Outbound off", toneBad)
	case p.QA.GaveUpRecent > 0 || p.QA.Failing:
		p.QAChip = chip("Degraded", toneWarn)
	default:
		p.QAChip = chip("Connected", toneOK)
	}

	switch {
	case strings.HasPrefix(p.API.State, "enabled") && (!p.API.QA || len(p.API.QAProducts) == 0):
		p.APIChip = chip("Degraded", toneWarn)
	case strings.HasPrefix(p.API.State, "enabled"):
		p.APIChip = chip("Enabled", toneOK)
	default:
		p.APIChip = chip("Disabled", toneBad)
	}

	if p.PR.GitHub == "on" {
		p.PR.GitHubChip = chip("On", toneOK)
	} else {
		p.PR.GitHubChip = chip("Off", toneBad)
	}
	// D-114: GitLab is optional: Disabled when not configured, Unusable when its setting is refused.
	switch {
	case p.PR.GitLab == "on":
		p.PR.GitLabChip = chip("On", toneOK)
	case p.PR.GitLab == "" || strings.Contains(p.PR.GitLab, "GAOS_GITLAB_HOST is not set"):
		p.PR.GitLabChip = chip("Disabled", toneBad)
	default:
		p.PR.GitLabChip = chip("Unusable", toneBad)
	}
	switch {
	case p.PR.StagingState == "enabled":
		p.PR.StagingChip = chip("Enabled", toneOK)
	case strings.HasPrefix(p.PR.StagingState, "unusable"):
		p.PR.StagingChip = chip("Unusable", toneBad)
	default:
		p.PR.StagingChip = chip("Disabled", toneBad)
	}
	switch {
	case p.PR.WA.State == "enabled":
		p.PR.WAChip = chip("Enabled", toneOK)
	case strings.HasPrefix(p.PR.WA.State, "enabled,"): // unencrypted, or linked to no product
		p.PR.WAChip = chip("Degraded", toneWarn)
	default:
		p.PR.WAChip = chip("Disabled", toneBad)
	}

	// The roll-up. The review needs the GitHub client, and pull-request
	// events reach GAOS only through the Brain Town reader (main.go's Drain).
	// A sub-part that is only not configured is a choice, not a fault.
	broken := func(c StatusChip) bool { return c.Label == "Unusable" || c.Label == "Degraded" }
	switch {
	case p.PR.GitHubChip.Tone != toneOK && p.PR.GitLabChip.Tone != toneOK:
		p.PRChip = chip("Off", toneBad)
	case p.BrainTownConsumerChip.Tone != toneOK:
		p.PRChip = chip("Partly connected", toneWarn)
	case broken(p.PR.StagingChip) || broken(p.PR.WAChip) || broken(p.PR.GitLabChip):
		p.PRChip = chip("Partly connected", toneWarn)
	default:
		p.PRChip = chip("Connected", toneOK)
	}

	// The task tracker (D-118 §8): the level trackerRow worked out, by precedence.
	switch p.Tracker.Level {
	case "unusable":
		p.TrackerChip = chip("Unusable", toneBad)
	case "degraded":
		p.TrackerChip = chip("Degraded", toneWarn)
	case "connected":
		p.TrackerChip = chip("Connected", toneOK)
	default:
		p.TrackerChip = chip("Off", toneBad)
	}
}

// chipLabels is the closed set of chip labels; a test holds the page to it.
var chipLabels = map[string]bool{"Connected": true, "Off": true, "Enabled": true, "Unusable": true,
	"Disabled": true, "Outbound off": true, "Degraded": true, "On": true, "Partly connected": true}

// prFlowRow is the pull-request flow's rows (D-088). A destination is masked
// here, so no template can render one whole.
func (s *server) prFlowRow(ctx context.Context, products []Product, now time.Time) PRFlowRow {
	r := PRFlowRow{GitHub: s.ghState, GitLab: s.glState, WA: s.wa.Status(), WriteToken: tokenKindLabel(s.writeTokenKind)}
	if r.GitHub == "" {
		r.GitHub = "off"
	}
	switch {
	case s.staging.enabled():
		r.StagingState = "enabled"
	case s.staging != nil && s.staging.why != "":
		r.StagingState = "unusable: " + s.staging.why
	default:
		r.StagingState = "disabled"
	}
	for _, p := range products {
		if at, ok := s.staging.LastCallback(p.ID); ok {
			r.StagingLast = append(r.StagingLast, StagingSeen{Product: p.Name, At: relSpan(now.Sub(at)) + " ago"})
		}
	}
	if cs, err := s.store.ListContacts(ctx); err == nil {
		r.ContactCount = len(cs)
	}
	return r
}

func nonEmpty(xs ...string) []string {
	out := xs[:0:0]
	for _, x := range xs {
		if x != "" {
			out = append(out, x)
		}
	}
	return out
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// trackerRow is the task-tracker block (D-118 §8). Endpoints, reasons, products lines and the
// people table are filled for an auto-fix admin only; everyone else sees names, states and
// counts. A number is masked here, so no template renders one whole.
func (s *server) trackerRow(ctx context.Context, products []Product, now time.Time, admin bool) TrackerRow {
	r := TrackerRow{Admin: admin, Level: "off"}
	l := s.tracker
	if l == nil || len(l.conns) == 0 {
		r.None = "no task-tracker profile is installed (GAOS_TRACKERS_DIR)"
	}
	for _, name := range l.sortedNames() {
		c := l.conns[name]
		row := TrackerConnRow{Name: name, State: "on", Breaker: c.cl.breaker(), MergeState: c.cl.mergeState(), WebWhy: c.cfg.webWhy}
		switch {
		case c.cfg.why != "":
			row.State = "unusable"
		case c.cfg.off != "":
			row.State = "off"
		}
		if admin {
			row.Reason = c.cfg.why
			if c.cfg.off != "" {
				row.Reason = c.cfg.off
			}
			row.Endpoint = c.cfg.addr
			if c.cfg.plain {
				row.Endpoint += " (loopback, unencrypted)"
			}
			for _, id := range sortedKeysS(c.cfg.products) {
				row.Products = append(row.Products, id+" "+c.cfg.products[id])
			}
		}
		snap := c.people.snapshot()
		row.Counts, row.Capped, row.LastErr = snap.Counts, snap.Capped, snap.LastErr
		row.Stale = snap.Loaded && snap.LastErr != ""
		if !snap.LastOK.IsZero() {
			row.Refreshed = relSpan(now.Sub(snap.LastOK)) + " ago"
		}
		row.Unchecked, _ = c.uncheckedRecent()
		r.Conns = append(r.Conns, row)
		if admin {
			for _, p := range snap.People {
				num := ""
				if p.usable() {
					num = maskDestination(p.WhatsApp)
				}
				login := ""
				if p.Checked {
					login = p.GitHub
				}
				r.People = append(r.People, TrackerPersonRow{Conn: name, Name: p.Name, Role: p.Role, Login: login, Number: num})
			}
		}
	}
	unusable, degraded, unrefreshed, enabled := false, false, false, 0
	for _, p := range products {
		m, err := s.store.Master(ctx, p.ID)
		if err != nil {
			continue
		}
		b, _ := thirdPartyOf(m, ThirdPartyTaskTracker)
		row := TrackerBindRow{ID: p.ID, Name: p.Name, Connection: b.Connection, Code: b.ProductCode, Enabled: b.Enabled,
			InTemplates: templateProducts()[p.ID]}
		for _, name := range l.sortedNames() {
			if c := l.conns[name]; c.cfg.products[p.ID] != "" {
				row.Options = append(row.Options, TrackerOption{Name: name, Selected: name == b.Connection})
			}
		}
		c, installed := l.conn(b.Connection)
		switch {
		case b.Connection == "":
		case !installed:
			row.Stale = "not installed"
		case c.cfg.products[p.ID] == "":
			row.Stale = "does not allow this product"
		}
		r.Binds = append(r.Binds, row)
		if !b.Enabled || b.Connection == "" {
			continue
		}
		enabled++
		switch {
		case !installed || c.cfg.why != "" || !c.allows(p.ID, b.ProductCode) || c.cl.breaker() == "auth":
			unusable = true
		case c.cfg.off != "" || c.cl.breaker() == "unavailable" || !row.InTemplates:
			degraded = true
		default:
			snap := c.people.snapshot()
			_, allUnchecked := c.uncheckedRecent()
			switch {
			case (snap.Loaded && snap.LastErr != "") || allUnchecked:
				degraded = true
			case snap.LastOK.IsZero():
				unrefreshed = true
			}
		}
	}
	switch {
	case unusable:
		r.Level = "unusable"
	case degraded:
		r.Level = "degraded"
	case enabled > 0 && !unrefreshed:
		r.Level = "connected"
	}
	return r
}

// sortedKeysS is a string map's keys, sorted.
func sortedKeysS(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
