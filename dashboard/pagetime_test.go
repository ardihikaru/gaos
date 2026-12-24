package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"html"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TC-1429 (D-160): the zone comes from an IANA name, and a wrong one never stops GAOS.
func TestThePageZoneSetting(t *testing.T) {
	summer := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		offset int
		logged bool
	}{
		"": {7, false}, "  ": {7, false}, "Asia/Jakarta": {7, false}, " UTC ": {0, false}, "America/New_York": {-4, false},
		"Mars/Base": {7, true}, "Local": {7, true}, "../etc/passwd": {7, true},
	} {
		var lines []string
		l := pageZoneOf(name, func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) })
		if _, off := summer.In(l).Zone(); off != c.offset*3600 {
			t.Errorf("%q gives an offset of %d s, want %d h", name, off, c.offset)
		}
		if got := len(lines) == 1; got != c.logged || len(lines) > 1 {
			t.Errorf("%q logged %q", name, lines)
		}
		if c.logged && strings.Contains(strings.Join(lines, ""), name) {
			t.Errorf("the log repeats the value %q", name)
		}
	}
}

// TC-1430 (D-160): the exact text of a time, and when the daily caps start again.
func TestThePageTime(t *testing.T) {
	was := pageZone
	t.Cleanup(func() { pageZone = was })
	at := time.Date(2026, 12, 23, 7, 23, 8, 0, time.UTC).Unix()
	midnight := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC).Unix()
	for _, c := range []struct {
		zone *time.Location
		got  func() string
		want string
	}{
		{defaultPageZone, func() string { return pageTime(at) }, "2026-12-23T14:23:08+07:00"},
		{time.UTC, func() string { return pageTime(at) }, "2026-12-23T07:23:08+00:00"},
		{defaultPageZone, func() string { return pageTime(0) }, ""},
		{defaultPageZone, func() string { return pageTime(-1) }, ""},
		{defaultPageZone, func() string { return capResets(midnight - 1) }, "2026-12-24T07:00:00+07:00"},
		{defaultPageZone, func() string { return capResets(midnight) }, "2026-12-25T07:00:00+07:00"},
	} {
		pageZone = c.zone
		if got := c.got(); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

// TC-1431 (D-160): the Result section says when the AI review finished and how long it took, and never guesses.
func TestTheResultSaysWhenTheReviewFinished(t *testing.T) {
	autoFixAdminsFile(t, 0o600, testEmail)
	e := newPREnv(t)
	srv := e.server(t)
	e.reviewed(t, verdictClean)
	const began, ended = int64(1766474393), int64(1766474585) // 192 s
	const again = "rv-100-2"
	finished := "The AI review finished at " + pageTime(ended) + ". It took 3m 12s from sending to answer."
	started, restarted := "The AI review started at "+pageTime(began)+".", "A new AI review started at "+pageTime(began)+"."
	set := func(status, reason string, runs ...TaskRunRecord) {
		e.s.mu.Lock()
		defer e.s.mu.Unlock()
		kept := e.s.tasks[:0:0]
		for _, c := range e.s.tasks {
			if c.ID == again {
				continue
			}
			if c.ID == prReviewCard {
				c.Status, c.BlockReason = status, reason
			}
			kept = append(kept, c)
		}
		e.s.tasks, e.s.runs = kept, runs
	}
	run := func(card string, attempt int, status, failure string, end int64) TaskRunRecord {
		return TaskRunRecord{ID: runIDFor(card, attempt), TaskID: card, DeskID: e.desk, Attempt: attempt, Status: status,
			FailureSignature: failure, StartedAt: began, EndedAt: end}
	}
	has := func(name string, want ...string) {
		t.Helper()
		e.pulls.kept = nil
		body := html.UnescapeString(do(t, srv, "GET", "/ui/repository-result/"+e.desk+"/"+prCard, nil, boCookies()...).Body.String())
		for _, x := range []string{finished, started, restarted} {
			if got, should := strings.Contains(body, x), len(want) > 0 && strings.Contains(strings.Join(want, "|"), x); got != should {
				t.Errorf("%s: %q present=%v in\n%s", name, x, got, body)
			}
		}
		if len(want) == 0 && strings.Contains(body, "AI review finished") {
			t.Errorf("%s: a time that is not known was shown", name)
		}
	}
	ok := run(prReviewCard, 2, RunStatusExited, "", ended)
	set(StatusDone, reasonReviewPosted)
	has("no run")
	set(StatusDone, reasonReviewPosted, run(prReviewCard, 1, RunStatusExited, "boom", began+5), ok)
	has("after a failed attempt", finished)
	set(StatusDone, reasonReviewPosted, ok, run(prReviewCard, 3, RunStatusExited, "boom", ended+9))
	has("the newest attempt failed")
	set(StatusReview, reasonChangesRequested, ok)
	has("findings that wait for a person", finished)
	set(StatusRunning, "", run(prReviewCard, 1, RunStatusRunning, "", 0))
	has("the first review runs", started)

	set(StatusDone, reasonReviewPosted, ok, run(again, 1, RunStatusRunning, "", 0))
	e.s.mu.Lock()
	e.s.tasks = append(e.s.tasks, TaskRecord{ID: again, DeskID: e.desk, Role: roleReviewerLegacy, DedupKey: "o/r#100:" + prJobReviewer + "-r2",
		Status: StatusRunning, Labels: []string{LabelPRReviewAuto}})
	e.s.mu.Unlock()
	has("a re-review runs", finished, restarted)

	set(StatusDone, reasonReviewPosted, ok)
	pr := *e.card(t).Entry.PR
	put := func(p repositoryPR) { e.edit(func(_ *TaskRecord, b *repositoryTaskEntry) { b.PR = &p }) }
	busy := pr
	busy.State, busy.Step, busy.At = repoPRWorking, stepMerge, time.Now().Unix()
	put(busy)
	has("a click's work is going on")
	merged := pr
	merged.Merged = &repoPRMerged{At: ended + 60}
	put(merged)
	has("merged", finished)
	put(pr)
	e.pull(func(p *ghPR) { p.State = "closed" })
	has("closed")
}

// TC-1432 (D-160): the Attempts table shows when each attempt finished.
func TestTheAttemptsTableShowsTheEnd(t *testing.T) {
	const at = int64(1766474585)
	v := buildTimingView("P", "T", CardTiming{Runs: []AttemptTiming{
		{Attempt: 1, Status: RunStatusExited, StartedAt: at - 60, EndedAt: at}, {Attempt: 2, Status: RunStatusRunning, StartedAt: at}}})
	if len(v.Attempts) != 2 || v.Attempts[0].Finished != pageTime(at) || v.Attempts[1].Finished != "" {
		t.Errorf("the attempts are %+v", v.Attempts)
	}
	src, err := os.ReadFile("templates/needs.html")
	if err != nil || !strings.Contains(string(src), "<th>Finished</th>") || !strings.Contains(string(src), "{{with .Finished}}<time") {
		t.Errorf("the table has no Finished column (%v)", err)
	}
}

// TC-1433 (D-160): only pageTime writes a time on a page. The rest is listed with its reason.
func TestOnlyPageTimeWritesATime(t *testing.T) {
	allowed := map[string]string{
		"pageTime":        "the one form",
		"clearDay":        "a date field's value",
		"store_arcade.go": "stored in the database",
		"braintown.go:At": "sent to Brain Town",
		"lightworkers.go": "a log line",
		"bell_notify.go":  "a UTC day key",
		"unitchecks.go":   "a UTC day key",
		"unitpoll.go":     "a UTC day key",
	}
	// Refusals that only reach the log.
	logText := map[string]bool{"autofix.go": true, "apidispatch.go": true}
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range sources {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			in := ""
			if fn, ok := d.(*ast.FuncDecl); ok {
				in = fn.Name.Name
			}
			ast.Inspect(d, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.KeyValueExpr:
					if k, ok := x.Key.(*ast.Ident); ok && allowed[name+":"+k.Name] != "" {
						return false
					}
				case *ast.CallExpr:
					if s, ok := x.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "Format" && allowed[in] == "" && allowed[name] == "" {
						t.Errorf("%s formats a date; a page uses pageTime", fset.Position(x.Pos()))
					}
				case *ast.BasicLit:
					if x.Kind == token.STRING && !logText[name] && (strings.Contains(x.Value, "00:00 UTC") || strings.Contains(x.Value, " WIB")) {
						t.Errorf("%s names a zone in words: %s", fset.Position(x.Pos()), firstN(x.Value, 80))
					}
				}
				return true
			})
		}
	}
	pages, err := filepath.Glob("templates/*.html")
	if err != nil || len(pages) == 0 {
		t.Fatalf("no templates: %v", err)
	}
	for _, p := range pages {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"00:00 UTC", " WIB"} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s names a zone in words: %q", p, bad)
			}
		}
	}
}
