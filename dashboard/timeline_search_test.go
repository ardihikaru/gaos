package main

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// TC-1360: the Timeline tab's search.
func TestTheTimelineIsSearched(t *testing.T) {
	srv, st := newTestServer(t)
	slug := slugOfProduct(t, st, "p-1")
	st.mu.Lock()
	for i := 0; i < 14; i++ {
		st.emit(TaskMoved, "p-1", fmt.Sprintf("Zebra crossing n%02d opened", i), KindInfo, EventPayload{})
	}
	st.emit(DispatchRefused, "p-1", "zebra <b>markup</b> refused", KindFail, EventPayload{})
	other := st.masters[1].ID
	st.emit(TaskMoved, other, "zebra of another product", KindInfo, EventPayload{})
	seq := st.events[len(st.events)-2].Seq
	st.mu.Unlock()
	cur := map[string]string{"HX-Current-URL": "https://gaos.example/p/" + slug + "/timeline?page=18"}
	get := func(q, page string) (body, address string) {
		rec := boardHX(t, srv, "GET", "/products/p-1?tab=timeline&page="+page+"&q="+url.QueryEscape(q), cur)
		return rec.Body.String(), rec.Header().Get("HX-Replace-Url")
	}
	rows := func(b string) int { return strings.Count(b, `<tr class="ev-row`) }

	// Every word must be in the row, in any order and letter case; every page is searched.
	for q, want := range map[string]int{
		"ZEBRA dispatchrefused":            1,
		"opened crossing zebra n13":        1,
		fmt.Sprintf("#%d", seq):            1,
		"  <b>markup</b>  ":                1,
		"zebra another":                    0,
		"zebra " + strings.Repeat("x", 90): 0,
	} {
		if b, _ := get(q, "1"); rows(b) != want {
			t.Errorf("the search %q shows %d row(s), want %d", q, rows(b), want)
		}
	}

	// The pages are the search's, and their links keep it. The address holds neither.
	b, address := get("zebra", "2")
	if rows(b) != 5 || !strings.Contains(b, "Showing 11–15 of 15") {
		t.Errorf("page 2 of the search shows %d row(s); want 5, the last of 15", rows(b))
	}
	if !regexp.MustCompile(`href="p/` + slug + `/timeline\?q=zebra"`).MatchString(b) {
		t.Error("the link to page 1 of the search lost its text")
	}
	if !strings.HasSuffix(address, "/p/"+slug+"/timeline") {
		t.Errorf("a search wrote the address %q; want the Timeline's own, with no text and no page", address)
	}
	if !strings.Contains(b, `value="zebra"`) || !strings.Contains(b, "Clear search") {
		t.Error("the box does not show the search, or there is no way to clear it")
	}

	// Nothing found: said, with the text escaped, and the box is still there.
	b, _ = get("<script>nothing", "18")
	if !strings.Contains(b, "No events match &ldquo;&lt;script&gt;nothing&rdquo;.") || !strings.Contains(b, `id="tlSearch"`) || strings.Contains(b, "<script>nothing") {
		t.Error("an empty search must say so with its text escaped, and keep the box")
	}

	// A blank search is no search.
	if b, _ = get("   ", "1"); rows(b) != 10 || strings.Contains(b, "Clear search") {
		t.Errorf("a blank search shows %d row(s); want the first page of everything", rows(b))
	}
	// The page address opens with the search too, as a link in a new tab does.
	if b := do(t, srv, "GET", "/p/"+slug+"/timeline?q=dispatchrefused+zebra", nil, boCookies()...).Body.String(); rows(b) != 1 {
		t.Errorf("the page address with a search shows %d row(s), want 1", rows(b))
	}
}
