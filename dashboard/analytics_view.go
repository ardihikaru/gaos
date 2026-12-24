package main

import (
	"context"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// The Analytics view (D-163, docs/designs/analytics.md §4, §5): the filter, the addresses, the policies' titles
// and, for an auto-fix admin only, the developers' names. analytics.go counts.

// analyticsHref is the view's own address, relative to the page's base; a default is left out.
func analyticsHref(f AnalyticsFilter) string {
	v := url.Values{}
	if f.By != "" && f.By != "day" {
		v.Set("by", f.By)
	}
	if f.Repo != "" {
		v.Set("repo", f.Repo)
	}
	if f.AllCodes {
		v.Set("codes", "all")
	}
	if len(v) == 0 {
		return "ui/bo/analytics"
	}
	return "ui/bo/analytics?" + v.Encode()
}

// analyticsFilterOf keeps what the page knows: anything else is the default.
func analyticsFilterOf(q url.Values, repos map[string]string) AnalyticsFilter {
	return AnalyticsFilter{By: analyticsSpanOf(q.Get("by")).By, Repo: repos[strings.ToLower(q.Get("repo"))], AllCodes: q.Get("codes") == "all"}
}

func (s *server) buildAnalytics(r *http.Request, bo *BOView) {
	bo.Title = "Analytics"
	bo.Sub = "Which coding policies the reviews found broken, where and when."
	rows, err := s.store.ReviewTallies(r.Context())
	if err != nil {
		log.Printf("analytics: the review rows could not be read: %v", err)
	}
	repos := analyticsRepos(rows)
	f, admin := analyticsFilterOf(r.URL.Query(), repos), prViewerIsAdmin(r)
	p := analyticsPage(rows, f, admin, time.Now(), pageZone)
	p.Missing = s.tally.Missing()
	// Taking a filter off is a filter change too: the browser is on the page already.
	from, _ := currentAddress(r)
	p.Enter = f == AnalyticsFilter{By: "day"} && from != "analytics"

	for _, span := range analyticsSpans {
		to := f
		to.By = span.By
		p.Periods = append(p.Periods, AnalyticsLink{Label: span.Label, Href: pageHref(analyticsHref(to)), Get: analyticsHref(to), On: to == f})
	}
	p.Repos = []AnalyticsOption{{Label: "All repositories", On: f.Repo == ""}}
	keys := make([]string, 0, len(repos))
	for k := range repos {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		p.Repos = append(p.Repos, AnalyticsOption{Value: repos[k], Label: repos[k], On: repos[k] == f.Repo})
	}
	if p.Heat.Hidden > 0 {
		all := f
		all.AllCodes = true
		p.Heat.All, p.Heat.AllGet = pageHref(analyticsHref(all)), analyticsHref(all)
	}

	s.analyticsTitles(r.Context(), p)
	if admin {
		s.analyticsNames(r.Context(), rows, p)
	}
	bo.Analytics = p
}

// analyticsTitles puts the policies' titles beside their codes. It never waits for GitHub.
func (s *server) analyticsTitles(ctx context.Context, p *AnalyticsPage) {
	kinds := map[string]string{"GO": policyKindBE, "FE": policyKindFE, "AT": policyKindAuto}
	read := map[string]*policyIndex{}
	title := func(code string) string {
		kind := kinds[strings.SplitN(code, "-", 2)[0]]
		idx, ok := read[kind]
		if !ok {
			idx, _ = s.policyNumbers.index(ctx, kind, false, 0) // with an error it is the last good one, or nil
			read[kind] = idx
		}
		if idx == nil {
			return ""
		}
		return idx.Policies[code].Title
	}
	for i := range p.Policies {
		p.Policies[i].Label = title(p.Policies[i].Key)
	}
	for _, c := range p.RepoCards {
		for i := range c.Bars {
			c.Bars[i].Label = title(c.Bars[i].Key)
		}
	}
	for i := range p.Heat.Rows {
		p.Heat.Rows[i].Title = title(p.Heat.Rows[i].Code)
	}
}

// analyticsNames puts the tracker's names beside the logins, for an auto-fix admin (BR-63). They come from the
// directories in memory of the products that own the rows, the first product first. The breaker is not asked: a
// directory that was read stays usable in an outage.
func (s *server) analyticsNames(ctx context.Context, rows []ReviewTally, p *AnalyticsPage) {
	owns := map[string]bool{}
	for _, r := range rows {
		owns[r.ProductID] = true
	}
	var conns []*trackerConn
	products, _ := s.store.Products(ctx)
	for _, i := range productOrder(products) {
		id := products[i].ID
		if !owns[id] {
			continue
		}
		m, err := s.store.Master(ctx, id)
		if err != nil {
			continue
		}
		if b, ok := s.tracker.binding(m); ok {
			if c, ok := s.tracker.conn(b.Connection); ok && c.allows(id, b.ProductCode) {
				conns = append(conns, c)
			}
		}
	}
	for _, bars := range [][]AnalyticsBar{p.People, p.MorePeople} {
		for i := range bars {
			b := &bars[i]
			if b.Key == "" {
				continue // not a person
			}
			for _, c := range conns {
				if who, ok := c.people.login(b.Key); ok && who.Name != "" {
					b.Label = who.Name
					break
				}
			}
			if b.Label == "" {
				b.Note = "not linked in the task tracker · " + b.Note
			}
		}
	}
}
