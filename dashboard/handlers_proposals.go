package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The Policy proposals page (D-152, docs/designs/policy-proposals.md §6): what the coding policies miss, for a
// person to decide. Every text on it may have been written by a model that read an untrusted pull request, so
// all of it is plain text to the templates.

// ProposalFilter is the page's narrowing, validated against what exists.
type ProposalFilter struct {
	Status, Product, Severity, ID string
	Page                          int
}

// ProposalsPage is the page's model: the list, or one proposal when Open is set.
type ProposalsPage struct {
	Filter    ProposalFilter
	Tabs      []AFTab
	ProdOpts  []AFOpt
	SevOpts   []AFOpt
	Rows      []ProposalRow
	Pager     Pager
	Empty     string // "" | "none" | "filtered"
	ResetHref string
	Open      *ProposalDetail
	Missing   string // an id nothing is found under
	Admin     bool
	Form      ProposalForm
}

// ProposalRow is one line of the list.
type ProposalRow struct {
	ID, Title, Product, Kind, Severity, Status, StatusLabel, Last, LastTitle, Href string
	Seen                                                                           int
	Policy                                                                         string        // an added proposal's policy id
	Card                                                                           *EvidenceCard // the newest card that counts, for the list
}

// ProposalPlace is one stored occurrence.
type ProposalPlace struct {
	Ref, URL, Place, Severity, Finding, Ago, Card, CardHref string
}

// ProposalDetail is one proposal with what a person does with it.
type ProposalDetail struct {
	ProposalRow
	Rule, Scope, Example, Label, PolicyID, Note, Decided string
	Rev, More                                            int
	Places                                               []ProposalPlace
	Draft, ForDev                                        string
	CloseHref, Post                                      string
	CanApprove, CanAdd, CanDismiss, CanReopen            bool
	IDHint                                               string
	Number                                               *ProposalNumber // nil once it is added or dismissed
	Evidence                                             *ProposalEvidence
}

// ProposalNumber is the Policy number block (D-157, docs/designs/policy-numbers.md §2).
type ProposalNumber struct {
	ID                   string // the kept number, else the recommended one
	Saved                bool
	Published            string // the title the kept number is published under
	SameTitle            bool
	Options              []SeriesOption
	None                 bool // no series matched
	Closest, ClosestName string
	Repo, File, FileURL  string
	Read, Problem        string
}

// SeriesOption is one series; its value is the number a proposal would get in it.
type SeriesOption struct {
	Value, Label string
	On, Full     bool
}

// ProposalForm fills the manual form's selects.
type ProposalForm struct {
	Products []ProductOption
	Kinds    []AFOpt
}

var proposalTabs = []struct{ Value, Label string }{
	{proposalOpen, "Open"}, {proposalApproved, "Approved"}, {proposalAdded, "Added"}, {proposalDismissed, "Dismissed"}, {"all", "All"},
}

var proposalKindLabels = []AFOpt{
	{Value: policyKindBE, Label: "Backend"}, {Value: policyKindFE, Label: "Frontend"}, {Value: policyKindAuto, Label: "Automation"},
}

func proposalKindLabel(kind string) string {
	for _, k := range proposalKindLabels {
		if k.Value == kind {
			return k.Label
		}
	}
	return kind
}

func proposalStatusLabel(status string) string {
	for _, t := range proposalTabs {
		if t.Value == status {
			return t.Label
		}
	}
	return status
}

// proposalsHref is the view's fragment address.
func proposalsHref(f ProposalFilter) string {
	v := url.Values{}
	if f.Status != "" && f.Status != proposalOpen {
		v.Set("status", f.Status)
	}
	if f.Product != "" {
		v.Set("product", f.Product)
	}
	if f.Severity != "" {
		v.Set("severity", f.Severity)
	}
	if f.ID != "" {
		v.Set("id", f.ID)
	}
	if f.Page > 1 {
		v.Set("page", strconv.Itoa(f.Page))
	}
	if len(v) == 0 {
		return "ui/bo/proposals"
	}
	return "ui/bo/proposals?" + v.Encode()
}

func openProposals(ps []PolicyProposal) int {
	n := 0
	for _, p := range ps {
		if p.Status == proposalOpen {
			n++
		}
	}
	return n
}

func (s *server) buildProposals(r *http.Request, bo *BOView, products []Product, all []PolicyProposal) {
	bo.Title = "Policy proposals"
	bo.Sub = "Serious problems a review found that no coding policy covers. They are not shown on the pull request. Decide which become a policy."
	q, now := r.URL.Query(), time.Now()
	ss, _ := sessionOf(r)
	_, past := s.mut(r).(readOnly)
	p := &ProposalsPage{Admin: autoFixAdmin(ss.Email) && !past, ResetHref: proposalsHref(ProposalFilter{}), Form: ProposalForm{Kinds: proposalKindLabels}}
	bo.Proposals = p

	names := map[string]string{}
	p.ProdOpts = []AFOpt{{Label: "Every product"}}
	f := ProposalFilter{Status: proposalOpen, Page: pageParam(q.Get("page"))}
	for _, pr := range products {
		names[pr.ID] = pr.Name
		if q.Get("product") == pr.ID {
			f.Product = pr.ID
		}
		p.ProdOpts = append(p.ProdOpts, AFOpt{Value: pr.ID, Label: pr.Name, On: f.Product == pr.ID})
		p.Form.Products = append(p.Form.Products, ProductOption{ID: pr.ID, Name: pr.Name})
	}
	for _, t := range proposalTabs {
		if q.Get("status") == t.Value {
			f.Status = t.Value
		}
	}
	p.SevOpts = []AFOpt{{Label: "High and critical"}}
	for _, sev := range []string{"critical", "high"} {
		if q.Get("severity") == sev {
			f.Severity = sev
		}
		p.SevOpts = append(p.SevOpts, AFOpt{Value: sev, Label: strings.ToUpper(sev[:1]) + sev[1:], On: f.Severity == sev})
	}

	if id := q.Get("id"); id != "" {
		for _, pp := range all {
			if pp.ID == id {
				f.ID = id
				p.Filter = f
				var idx *policyIndex
				var why error
				if pp.Status == proposalOpen || pp.Status == proposalApproved {
					idx, why = s.policyNumbers.index(r.Context(), pp.Kind, false, policyIndexPageWait)
				}
				p.Open = proposalDetail(pp, names[pp.ProductID], f, now)
				if pp.Status == proposalAdded {
					p.Open.Evidence = s.proposalEvidence(r.Context(), pp, names, p.Admin && !ss.ReadOnly, now)
				}
				p.Open.number(pp, all, idx, policyIndexProblem(why, pp.Kind, s.policyNumbers.repo(pp.Kind)), now)
				return
			}
		}
		if proposalIDRe.MatchString(id) {
			p.Missing = id
		}
	}

	counts, shown := map[string]int{}, []PolicyProposal{}
	for _, pp := range all {
		if (f.Product != "" && pp.ProductID != f.Product) || (f.Severity != "" && pp.Severity != f.Severity) {
			continue
		}
		counts[pp.Status]++
		counts["all"]++
		if f.Status == "all" || pp.Status == f.Status {
			shown = append(shown, pp)
		}
	}
	for _, t := range proposalTabs {
		g := f
		g.Status, g.Page = t.Value, 0
		p.Tabs = append(p.Tabs, AFTab{Label: t.Label, Count: counts[t.Value], On: t.Value == f.Status, Href: proposalsHref(g)})
	}
	p.Pager = paginate(len(shown), f.Page, tablePageSize, func(n int) (string, string) {
		g := f
		g.Page = n
		return proposalsHref(g), pageHref(proposalsHref(g))
	})
	p.Pager.Label = "Policy proposal pages"
	if f.Page = p.Pager.Page; f.Page <= 1 {
		f.Page = 0
	}
	p.Filter = f
	var cards []PolicyCard
	if slices.ContainsFunc(shown, func(pp PolicyProposal) bool { return pp.Status == proposalAdded }) {
		cards, _ = s.store.PolicyCards(r.Context())
	}
	for _, pp := range sliceFor(shown, p.Pager) {
		row := proposalRow(pp, names[pp.ProductID], f, now)
		if pp.Status == proposalAdded {
			row.Policy = pp.PolicyID
			if c := countingCard(cards, pp); c != nil {
				row.Card = evidenceCard(*c, pp, names, now)
			}
		}
		p.Rows = append(p.Rows, row)
	}
	switch {
	case len(all) == 0:
		p.Empty = "none"
	case len(shown) == 0:
		p.Empty = "filtered"
	}
}

func proposalRow(pp PolicyProposal, product string, f ProposalFilter, now time.Time) ProposalRow {
	f.ID = pp.ID
	if product == "" {
		product = pp.ProductID
	}
	return ProposalRow{ID: pp.ID, Title: pp.Title, Product: product, Kind: proposalKindLabel(pp.Kind), Severity: pp.Severity, Status: pp.Status,
		StatusLabel: proposalStatusLabel(pp.Status), Seen: pp.Seen, Last: agoAt(pp.LastAt(), now),
		LastTitle: time.Unix(pp.LastAt(), 0).UTC().Format("2006-01-02 15:04 UTC"), Href: proposalsHref(f)}
}

func proposalPlaces(pp PolicyProposal, now time.Time) []ProposalPlace {
	var out []ProposalPlace
	for _, o := range pp.Occurrences {
		pl := ProposalPlace{Severity: o.Severity, Finding: o.Finding, Ago: agoAt(o.At, now), Card: o.Card}
		if o.Repo != "" && o.Number > 0 {
			pl.Ref = o.Repo + "#" + strconv.Itoa(o.Number)
			pl.URL = prGitHubURL(o.Repo, o.Number)
		}
		if o.Path != "" {
			pl.Place = o.Path + ":" + strconv.Itoa(o.Line)
		}
		out = append(out, pl)
	}
	return out
}

func proposalDetail(pp PolicyProposal, product string, f ProposalFilter, now time.Time) *ProposalDetail {
	can := func(action string) bool { return containsFold(proposalMoves[action].From, pp.Status) }
	d := &ProposalDetail{ProposalRow: proposalRow(pp, product, f, now), Rule: pp.Rule, Scope: pp.Scope, Example: pp.Example,
		Label: pp.Label, PolicyID: pp.PolicyID, Note: pp.Note, Rev: pp.Rev, Places: proposalPlaces(pp, now),
		ForDev:     proposalForDev(pp),
		CanApprove: can(proposalApprove), CanAdd: can(proposalAdd), CanDismiss: can(proposalDismiss), CanReopen: can(proposalReopen),
		IDHint: policyIDPrefix(pp.Kind) + "-512"}
	d.More = max(0, pp.Seen-len(d.Places))
	if pp.ChangedBy != "" {
		d.Decided = agoAt(pp.ChangedAt, now) + " by " + pp.ChangedBy
	}
	f.ID = pp.ID
	d.Post = strings.TrimPrefix(proposalsHref(f), "ui/bo/proposals")
	f.ID = ""
	d.CloseHref = proposalsHref(f)
	return d
}

// number fills the Policy number block and the draft that uses the number.
func (d *ProposalDetail) number(pp PolicyProposal, all []PolicyProposal, idx *policyIndex, problem string, now time.Time) {
	if pp.Status != proposalOpen && pp.Status != proposalApproved {
		d.Draft = proposalDraft(pp, pp.PolicyID, idx)
		return
	}
	n := &ProposalNumber{ID: pp.DraftID, Saved: pp.DraftID != "", Problem: problem}
	d.Number = n
	if n.Saved {
		d.IDHint = pp.DraftID
	}
	if idx != nil {
		n.Repo, n.Read = idx.Repo, agoAt(idx.At.Unix(), now)
		order, closest, ok := idx.rank(pp)
		chosen, held := policySeriesOf(pp.DraftID), numbersHeld(all, pp.ID)
		if !n.Saved && ok {
			chosen = order[0]
		}
		n.None = !ok && !n.Saved
		if ok {
			n.Closest, n.ClosestName = closest.ID, closest.Title
			if len(order) > 2 { // the best two first, the rest by number
				slices.Sort(order[2:])
			}
		}
		for i, id := range order {
			s := idx.find(id)
			next, free := idx.nextNumber(id, held)
			o := SeriesOption{Value: next, Label: id, On: id == chosen, Full: !free}
			if s.Name != "" {
				o.Label += " — " + s.Name
			}
			switch {
			case n.Saved && o.On:
				o.Value, o.Full = pp.DraftID, false
				o.Label += " · " + pp.DraftID + " saved"
			case !free:
				o.Label += " · full"
			default:
				o.Label += " · next " + next
			}
			if ok && i == 0 {
				o.Label += " (suggested)"
			}
			n.Options = append(n.Options, o)
			if o.On {
				if !n.Saved {
					n.ID = next
				}
				if n.File = strings.TrimPrefix(s.File, "policies/"); n.File != "" {
					n.FileURL = "https://github.com/" + idx.Repo + "/blob/HEAD/" + s.File
				}
			}
		}
		if e, found := idx.Policies[pp.DraftID]; found {
			n.Published, n.SameTitle = e.Title, samePolicyTitle(pp.Title, e.Title)
			if n.Published == "" {
				n.Published = "(no title)"
			}
		}
	}
	d.Draft = proposalDraft(pp, n.ID, idx)
}

// proposalForDev is what a person sends to the developer: the newest finding, which the pull request does not show.
func proposalForDev(p PolicyProposal) string {
	var b strings.Builder
	finding := p.Title
	if len(p.Occurrences) > 0 {
		o := p.Occurrences[0]
		if o.Finding != "" {
			finding = o.Finding
		}
		if u := prGitHubURL(o.Repo, o.Number); u != "" {
			b.WriteString(u + "\n\n")
		}
	}
	b.WriteString(finding + "\n")
	if p.Example != "" {
		b.WriteString("\n" + mdFenced("", p.Example) + "\n")
	}
	b.WriteString("\nNo coding policy covers this yet. It is proposed as " + p.ID + ".\n")
	return b.String()
}

// ---- the writes ----

var errProposalAdmin = errors.New("Only an auto-fix admin decides policy proposals.")

func (s *server) proposalAdmin(w http.ResponseWriter, r *http.Request) (session, Store, bool) {
	ss, ok := sessionOf(r)
	if !ok || ss.Email == "" {
		s.requireBO(w, r)
		return session{}, nil, false
	}
	if !autoFixAdmin(ss.Email) {
		s.failStatus(w, r, errProposalAdmin, http.StatusForbidden)
		return session{}, nil, false
	}
	st := s.mut(r)
	if _, past := st.(readOnly); past {
		s.failStatus(w, r, reject(replayRefusal), http.StatusConflict)
		return session{}, nil, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	if err := r.ParseForm(); err != nil {
		s.failStatus(w, r, reject("The form could not be read. It may be too long."), http.StatusBadRequest)
		return session{}, nil, false
	}
	return ss, st, true
}

// proposalSecret refuses a typed text a secret detector matches: it would be stored, shown and sent to agents.
func (s *server) proposalSecret(w http.ResponseWriter, r *http.Request, texts ...string) bool {
	for _, t := range texts {
		if screenBody(t) {
			s.failStatus(w, r, reject("One of the texts looks like it holds a password, token or key. Remove it and try again."), http.StatusUnprocessableEntity)
			return true
		}
	}
	return false
}

func (s *server) proposalFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errProposalNotFound), errors.Is(err, ErrNotFound):
		s.failStatus(w, r, errProposalNotFound, http.StatusNotFound)
	case errors.Is(err, errProposalStale):
		s.failStatus(w, r, err, http.StatusConflict)
	case errors.Is(err, ErrRejected):
		s.failStatus(w, r, err, http.StatusUnprocessableEntity)
	default:
		s.fail(w, r, err)
	}
}

// POST /proposals/{id}/{action} — approve, add, dismiss, reopen or redact.
func (s *server) handleProposalDecide(w http.ResponseWriter, r *http.Request) {
	ss, st, ok := s.proposalAdmin(w, r)
	if !ok {
		return
	}
	id, action := r.PathValue("id"), r.PathValue("action")
	rev, value := atoiDefault(r.PostFormValue("rev"), -1), r.PostFormValue("value")
	if s.proposalSecret(w, r, value) {
		return
	}
	var res Result
	var err error
	if action == proposalRedact {
		res, err = st.RedactPolicyProposal(r.Context(), id, rev, ss.Email)
	} else {
		res, err = st.DecidePolicyProposal(r.Context(), id, action, value, rev, ss.Email)
	}
	if err != nil {
		s.proposalFail(w, r, err)
		return
	}
	if action == proposalApprove {
		res = s.numberApproved(r, st, res, ss.Email)
	}
	s.renderBOView(w, r, res, "proposals")
}

// numberApproved gives a proposal that was approved just now its number, when it has none. The approval stands
// whatever happens here; the answer says what became of the number.
func (s *server) numberApproved(r *http.Request, st Store, res Result, actor string) Result {
	if len(res.PolicyProposals) != 1 || res.PolicyProposals[0].DraftID != "" || s.policyNumbers.repo(res.PolicyProposals[0].Kind) == "" {
		return res
	}
	p, shown := res.PolicyProposals[0], r.PostFormValue("number")
	idx, err := s.policyNumbers.index(r.Context(), p.Kind, true, policyIndexPageWait)
	if err != nil {
		res.Toast += " It has no policy number yet: " + policyIndexProblem(err, p.Kind, s.policyNumbers.repo(p.Kind))
		return res
	}
	series := policySeriesOf(shown)
	if series == "" {
		order, _, ok := idx.rank(p)
		if !ok {
			res.Toast += " It has no policy number yet: choose a series and press Sync."
			return res
		}
		series = order[0]
	}
	num, err := st.NumberPolicyProposal(r.Context(), p.ID, p.Rev, idx, series, false, actor)
	if err != nil || len(num.PolicyProposals) != 1 {
		why := "press Sync."
		if err != nil {
			why = err.Error()
		}
		res.Toast += " It has no policy number yet: " + why
		return res
	}
	got := num.PolicyProposals[0].DraftID
	num.Toast = res.Toast + " Its policy number is " + got + "."
	if policyNumberRe.MatchString(shown) && shown != got {
		num.Toast += " " + shown + " was taken meanwhile."
	}
	num.NewEvents = append(res.NewEvents, num.NewEvents...)
	return num
}

// POST /proposals/{id}/sync — read the policy repository now and keep the next number of the chosen series.
func (s *server) handleProposalSync(w http.ResponseWriter, r *http.Request) {
	ss, st, ok := s.proposalAdmin(w, r)
	if !ok {
		return
	}
	id, rev, number := r.PathValue("id"), atoiDefault(r.PostFormValue("rev"), -1), r.PostFormValue("number")
	if number != "" && !policyNumberRe.MatchString(number) {
		s.proposalFail(w, r, reject("Choose one of the policy series."))
		return
	}
	var p PolicyProposal
	for _, one := range s.allProposals(r.Context()) {
		if one.ID == id {
			p = one
		}
	}
	if p.ID == "" {
		s.proposalFail(w, r, errProposalNotFound)
		return
	}
	idx, err := s.policyNumbers.index(r.Context(), p.Kind, true, policyIndexTimeout)
	if err != nil {
		s.proposalFail(w, r, reject(policyIndexProblem(err, p.Kind, s.policyNumbers.repo(p.Kind))))
		return
	}
	series := policySeriesOf(cmp.Or(number, p.DraftID))
	if series == "" {
		order, _, matched := idx.rank(p)
		if !matched {
			s.renderBOView(w, r, Result{Toast: "The policies were read. No series matches: choose one, then press Sync."}, "proposals")
			return
		}
		series = order[0]
	}
	res, err := st.NumberPolicyProposal(r.Context(), id, rev, idx, series, r.PostFormValue("next") == "1", ss.Email)
	if err != nil {
		s.proposalFail(w, r, err)
		return
	}
	if len(res.PolicyProposals) == 0 {
		res.Toast = "The policies were read. " + p.DraftID + " is still free, and it is kept for " + id + "."
		if _, published := idx.Policies[p.DraftID]; published {
			res.Toast = p.DraftID + " is published now. Say below whether it is this policy."
		}
	}
	s.renderBOView(w, r, res, "proposals")
}

// POST /proposals — a gap a person found.
func (s *server) handleProposalAdd(w http.ResponseWriter, r *http.Request) {
	ss, st, ok := s.proposalAdmin(w, r)
	if !ok {
		return
	}
	p, err := proposalFromForm(r)
	if err != nil {
		s.failStatus(w, r, err, http.StatusUnprocessableEntity)
		return
	}
	finding := ""
	if len(p.Occurrences) > 0 {
		finding = p.Occurrences[0].Finding
	}
	if s.proposalSecret(w, r, p.Title, p.Rule, p.Scope, p.Example, finding) {
		return
	}
	res, err := st.AddPolicyProposal(r.Context(), p, ss.Email)
	if err != nil {
		s.proposalFail(w, r, err)
		return
	}
	s.renderBOView(w, r, res, "proposals")
}

// proposalFromForm reads and checks the manual form. A text that is too long is refused, never cut.
func proposalFromForm(r *http.Request) (PolicyProposal, error) {
	line := func(k string) string { return strings.Join(strings.Fields(policyVisible(r.PostFormValue(k))), " ") }
	block := func(k string) string { return strings.TrimSpace(policyVisible(r.PostFormValue(k))) }
	p := PolicyProposal{ProductID: line("product"), Kind: line("kind"), Severity: line("severity"), Title: line("title"),
		Rule: line("rule"), Scope: line("scope"), Example: strings.Trim(policyVisible(r.PostFormValue("example")), "\n")}
	finding := block("finding")
	known := false
	for _, k := range proposalKindLabels {
		known = known || k.Value == p.Kind
	}
	if !known {
		return p, reject("Choose which policies this belongs to.")
	}
	if p.Severity != "high" && p.Severity != "critical" {
		return p, reject("A proposal is high or critical.")
	}
	if p.Title == "" || finding == "" {
		return p, reject("A proposal needs a title and what was found.")
	}
	for _, c := range []struct {
		name, text string
		max        int
	}{{"title", p.Title, gapTitleMax}, {"rule", p.Rule, gapRuleMax}, {"scope", p.Scope, gapScopeMax},
		{"example", p.Example, gapExampleMax}, {"finding", finding, gapFindingMax}} {
		if len(c.text) > c.max {
			return p, reject(fmt.Sprintf("The %s is too long: at most %d characters.", c.name, c.max))
		}
	}
	occ := PolicyOccurrence{Severity: p.Severity, Finding: finding}
	if ref := strings.TrimSpace(r.PostFormValue("ref")); ref != "" {
		owner, repo, n, ok := parsePRLink(ref)
		if !ok {
			return p, reject(reviewRefBad)
		}
		occ.Repo, occ.Number = owner+"/"+repo, n
	}
	p.Occurrences = []PolicyOccurrence{occ}
	return p, nil
}

// allProposals is what the menu's count and the page read; nil when the store cannot answer.
func (s *server) allProposals(ctx context.Context) []PolicyProposal {
	ps, err := s.store.PolicyProposals(ctx)
	if err != nil {
		return nil
	}
	return ps
}
