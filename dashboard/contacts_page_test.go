package main

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// The Contacts page (D-110, docs/designs/notify-links-contacts-automation-planner.md §6.3, §6.4).

// contactsPage is the Contacts view as a signed-in account sees it.
func contactsPage(t *testing.T, srv *server) string {
	t.Helper()
	w := do(t, srv, "GET", "/ui/bo/contacts", nil, boCookies()...)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /ui/bo/contacts answered %d", w.Code)
	}
	return w.Body.String()
}

func contactOf(t *testing.T, st Store, productID, login string) (Contact, bool) {
	t.Helper()
	for _, c := range mustContacts(t, st) {
		if c.ProductID == productID && c.GitHubLogin == login {
			return c, true
		}
	}
	return Contact{}, false
}

// TC-927: a contact write is an auto-fix admin's. Anyone else is answered 403 on a save and on a
// delete, and changes nothing; their page shows the table (short-masked manual destinations, words
// only for tracker destinations) with no form, no Remove and no tracker people. An admin sees the
// form, the people datalist (logins and names), informative masked destinations for manual and
// tracker-backed contacts, and never a raw tracker number.
func TestOnlyAnAdminChangesContacts(t *testing.T) {
	ctx := context.Background()
	srv, st := newTestServer(t)
	srv.tracker = trTestLink(t, st, trFlowFake())
	trBindOn(t, st, "p-1")
	if err := srv.tracker.conns["acme"].people.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertContact(ctx, Contact{GitHubLogin: "kept", Destination: "6285550002222"}, testEmail); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertContact(ctx, Contact{ProductID: "p-1", GitHubLogin: "dev", Destination: DestTracker}, testEmail); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GAOS_AUTOFIX_ADMINS", "")
	if w := formPost(t, srv, "/contacts", "githubLogin=dev&destination=6285550001111", true); w.Code != http.StatusForbidden ||
		!strings.Contains(w.Body.String(), "only an auto-fix admin may change contacts") {
		t.Errorf("a non-admin save answered %d, want 403 with the refusal: %s", w.Code, w.Body.String())
	}
	if _, ok := contactOf(t, st, "", "dev"); ok {
		t.Error("a non-admin save was stored")
	}
	if w := formPost(t, srv, "/contacts/delete", "githubLogin=kept&productId=", true); w.Code != http.StatusForbidden {
		t.Errorf("a non-admin delete answered %d, want 403", w.Code)
	}
	if _, ok := contactOf(t, st, "", "kept"); !ok {
		t.Error("a non-admin delete removed the contact")
	}
	body := contactsPage(t, srv)
	if !strings.Contains(body, "Only an auto-fix admin can change contacts") {
		t.Error("a non-admin's page does not say who can change contacts")
	}
	for _, leak := range []string{`id="contactsForm"`, "<datalist", `<option value="dev"`, "Dev One", `hx-post="contacts/delete"`, trNumberDev, maskDestination(trNumberDev), maskDestinationAdmin(trNumberDev)} {
		if strings.Contains(body, leak) {
			t.Errorf("a non-admin's page carries %q", leak)
		}
	}
	if !strings.Contains(body, `<span class="mono">kept</span>`) || strings.Contains(body, "6285550002222") {
		t.Error("a non-admin's page must list the contact, its destination masked")
	}

	autoFixAdminsFile(t, 0o600, testEmail)
	body = contactsPage(t, srv)
	for _, want := range []string{`id="contactsForm"`, `<datalist id="ctPeople">`, `<option value="dev" label="Dev One">`,
		`<option value="qa-one" label="QA One">`, `hx-post="contacts/delete"`, `name="default" value="1"`, `name="notifyOn" value="*" checked`,
		maskDestinationAdmin("6285550002222"), maskDestinationAdmin(trNumberDev)} {
		if !strings.Contains(body, want) {
			t.Errorf("an admin's page lacks %q", want)
		}
	}
	for _, leak := range []string{trNumberDev, trNumberQA, maskDestinationAdmin(trNumberQA)} {
		if strings.Contains(body, leak) {
			t.Errorf("an admin's page carries the tracker number %q", leak)
		}
	}
	if w := formPost(t, srv, "/contacts/delete", "githubLogin=kept&productId=", true); w.Code != http.StatusOK {
		t.Errorf("an admin delete answered %d", w.Code)
	}
	if _, ok := contactOf(t, st, "", "kept"); ok {
		t.Error("an admin delete left the contact")
	}
}

// TC-928: the form's choices reach the registry. One notifyOn per ticked box; the legacy single
// comma-separated value is still split; Everything ("*"), or nothing ticked, is everything (the empty
// list); the Default recipient box stores the login "*" whatever the account field held. The answer
// is the Contacts page, with "Default recipient" and "From the task tracker" in words.
func TestTheContactsPageSavesItsChoices(t *testing.T) {
	autoFixAdminsFile(t, 0o600, testEmail)
	srv, st := newTestServer(t)
	post := func(v url.Values) string {
		t.Helper()
		w := formPost(t, srv, "/contacts", v.Encode(), true)
		if w.Code != http.StatusOK {
			t.Fatalf("save %v answered %d: %s", v, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	notifyOn := func(product, login string) []string {
		t.Helper()
		c, ok := contactOf(t, st, product, login)
		if !ok {
			t.Fatalf("no contact %s|%s", product, login)
		}
		return c.NotifyOn
	}

	body := post(url.Values{"productId": {"p-1"}, "githubLogin": {"dev"}, "destination": {"+62 855-5000-1111"},
		"notifyOn": {"review:medium", "e2e:failure", "automation:planned"}})
	if got := notifyOn("p-1", "dev"); !reflect.DeepEqual(got, []string{"review:medium", "e2e:failure", "automation:planned"}) {
		t.Errorf("repeated notifyOn stored %v", got)
	}
	if !strings.Contains(body, `id="boContacts"`) || !strings.Contains(body, `<span class="chip">automation:planned</span>`) {
		t.Error("a save does not answer with the Contacts page and the contact's kinds")
	}

	post(url.Values{"githubLogin": {"qa"}, "destination": {"6285550003333"}, "notifyOn": {"review:high, unit:failure"}})
	if got := notifyOn("", "qa"); !reflect.DeepEqual(got, []string{"review:high", "unit:failure"}) {
		t.Errorf("the legacy comma value stored %v", got)
	}

	post(url.Values{"githubLogin": {"lead"}, "destination": {"6285550004444"}, "notifyOn": {"*", "review:high"}})
	if got := notifyOn("", "lead"); len(got) != 0 {
		t.Errorf("Everything stored %v, want the empty list", got)
	}
	post(url.Values{"githubLogin": {"ops"}, "destination": {"tracker"}})
	if got := notifyOn("", "ops"); len(got) != 0 {
		t.Errorf("no notifyOn stored %v, want the empty list", got)
	}

	body = post(url.Values{"productId": {"p-1"}, "default": {"1"}, "githubLogin": {"someone"}, "destination": {"120363000000000001@g.us"}})
	if _, ok := contactOf(t, st, "p-1", DefaultRecipient); !ok {
		t.Error("the Default recipient box did not store the login *")
	}
	if _, ok := contactOf(t, st, "p-1", "someone"); ok {
		t.Error("the Default recipient box stored the account field too")
	}
	for _, want := range []string{"Default recipient</td>", "From the task tracker", "All products"} {
		if !strings.Contains(body, want) {
			t.Errorf("the Contacts page lacks %q", want)
		}
	}
	if strings.Contains(body, maskDestination("tracker")) {
		t.Error("a tracker destination is shown masked instead of in words")
	}

	// The default recipient has no tracker number: refused, nothing stored.
	if w := formPost(t, srv, "/contacts", url.Values{"default": {"1"}, "destination": {"tracker"}}.Encode(), true); w.Code == http.StatusOK {
		t.Error("a default recipient with a tracker destination was accepted")
	}
	if _, ok := contactOf(t, st, "", DefaultRecipient); ok {
		t.Error("a refused default recipient was stored")
	}
}

// TC-1018: the GitHub-account datalist is the union of the people of every profile an enabled
// binding names, one per login; a profile no binding names adds nobody.
func TestContactsDatalistUnion(t *testing.T) {
	ctx := context.Background()
	srv, st := newTestServer(t)
	fa := trFlowFake()
	fb := &fakeTracker{users: []trPerson{
		{ID: "b-1", Username: "dev.beta", Name: "Dev Beta", GitHub: "DEV", Checked: true},
		{ID: "b-2", Username: "only.beta", Name: "Only Beta", GitHub: "only-beta", Checked: true},
	}}
	srv.tracker = trTwoLinks(t, st, fa, fb)
	for _, name := range []string{"acme", "beta"} {
		if err := srv.tracker.conns[name].people.refresh(ctx); err != nil {
			t.Fatal(err)
		}
	}
	autoFixAdminsFile(t, 0o600, testEmail)
	trBindOn(t, st, "p-1")
	body := contactsPage(t, srv)
	if !strings.Contains(body, `<option value="dev"`) || !strings.Contains(body, `<option value="qa-one"`) || strings.Contains(body, "only-beta") {
		t.Errorf("with only acme bound the list must be acme's people: %s", body)
	}
	st.SetThirdParty(ctx, "p-2", ThirdPartyLink{Kind: ThirdPartyTaskTracker, Enabled: true, Connection: "beta", ProductCode: "BETA"}, testEmail)
	body = contactsPage(t, srv)
	if !strings.Contains(body, "only-beta") || strings.Count(strings.ToLower(body), `<option value="dev"`) != 1 || strings.Contains(body, "Dev Beta") {
		t.Errorf("with both bound the list must be one de-duplicated union, acme first: %s", body)
	}
}

// TC-1132: the Contacts table is paged like every other back-office list (D-097), listPageSize
// (five) rows a page. Seven contacts give a first page of five with a link to page 2, a second
// page of two, and a page past the end clamps to the last one; ?product= survives the page links.
func TestTheContactsTableIsPagedByFive(t *testing.T) {
	ctx := context.Background()
	srv, st := newTestServer(t)
	logins := []string{"pg-a", "pg-b", "pg-c", "pg-d", "pg-e", "pg-f", "pg-g"}
	for _, l := range logins {
		if _, err := st.UpsertContact(ctx, Contact{GitHubLogin: l, Destination: "6285550003333"}, testEmail); err != nil {
			t.Fatal(err)
		}
	}
	shown := func(body string) (n int) {
		for _, l := range logins {
			if strings.Contains(body, `<span class="mono">`+l+`</span>`) {
				n++
			}
		}
		return n
	}
	body := contactsPage(t, srv)
	if n := shown(body); n != listPageSize {
		t.Fatalf("the first contacts page lists %d contacts, want %d", n, listPageSize)
	}
	if !strings.Contains(body, "Showing 1–5 of 7") || !strings.Contains(body, `hx-get="ui/bo/contacts?page=2"`) {
		t.Errorf("the first contacts page has no pager to page 2: %s", body)
	}
	w := do(t, srv, "GET", "/ui/bo/contacts?page=2", nil, boCookies()...)
	if n := shown(w.Body.String()); w.Code != http.StatusOK || n != 2 || !strings.Contains(w.Body.String(), "Showing 6–7 of 7") {
		t.Errorf("the second contacts page answered %d with %d contacts, want 200 with 2", w.Code, n)
	}
	w = do(t, srv, "GET", "/ui/bo/contacts?page=99", nil, boCookies()...)
	if !strings.Contains(w.Body.String(), "Showing 6–7 of 7") {
		t.Errorf("a contacts page past the end did not clamp to the last page")
	}
	w = do(t, srv, "GET", "/ui/bo/contacts?product=p-1", nil, boCookies()...)
	if !strings.Contains(w.Body.String(), `hx-get="ui/bo/contacts?product=p-1&amp;page=2"`) {
		t.Errorf("the contacts page links drop ?product=")
	}
}

// TC-1135: the Contacts table filters by ?q= (the account or the name, case-insensitive) and by
// ?product= (that product's contacts plus the all-products ones); a filter that matches nothing
// says so, the page links keep the filter, and Clear filters appears only while one is set.
func TestTheContactsTableFilters(t *testing.T) {
	ctx := context.Background()
	srv, st := newTestServer(t)
	for _, c := range []Contact{
		{GitHubLogin: "alice-gh", DisplayName: "Alice", Destination: "6285550004444"},
		{ProductID: "p-1", GitHubLogin: "bob-gh", DisplayName: "Bobby", Destination: "6285550004444"},
		{ProductID: "p-2", GitHubLogin: "carol-gh", DisplayName: "Carol", Destination: "6285550004444"},
	} {
		if _, err := st.UpsertContact(ctx, c, testEmail); err != nil {
			t.Fatal(err)
		}
	}
	get := func(q string) string {
		w := do(t, srv, "GET", "/ui/bo/contacts"+q, nil, boCookies()...)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /ui/bo/contacts%s answered %d", q, w.Code)
		}
		return w.Body.String()
	}
	has := func(body, login string) bool { return strings.Contains(body, `<span class="mono">`+login+`</span>`) }
	body := get("")
	if !has(body, "alice-gh") || !has(body, "bob-gh") || !has(body, "carol-gh") || strings.Contains(body, "Clear filters") {
		t.Errorf("the unfiltered contacts page must list every contact and offer no Clear filters")
	}
	if body = get("?q=BOBBY"); !has(body, "bob-gh") || has(body, "alice-gh") || has(body, "carol-gh") || !strings.Contains(body, "Clear filters") {
		t.Errorf("?q= must match the name case-insensitively and keep only that contact")
	}
	if body = get("?q=carol-g"); !has(body, "carol-gh") || has(body, "bob-gh") {
		t.Errorf("?q= must match the account")
	}
	if body = get("?product=p-1"); !has(body, "bob-gh") || !has(body, "alice-gh") || has(body, "carol-gh") {
		t.Errorf("?product= must keep that product's contacts and the all-products ones")
	}
	if body = get("?q=nobody"); !strings.Contains(body, "No contacts match these filters.") || strings.Contains(body, "No contacts yet.") {
		t.Errorf("a filter that matches nothing must say so, not claim the registry is empty")
	}
	for i := 0; i < 6; i++ {
		if _, err := st.UpsertContact(ctx, Contact{GitHubLogin: fmt.Sprintf("dev-%d", i), Destination: "6285550004444"}, testEmail); err != nil {
			t.Fatal(err)
		}
	}
	if body = get("?q=dev"); !strings.Contains(body, `hx-get="ui/bo/contacts?q=dev&amp;page=2"`) {
		t.Errorf("the contacts page links drop ?q=")
	}
}
