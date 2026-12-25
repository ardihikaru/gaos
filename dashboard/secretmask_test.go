package main

import (
	"reflect"
	"strings"
	"testing"
)

// A password in a pull request is hidden from the AI (D-183, docs/designs/hide-pr-secrets.md).

// TC-1540
func TestHideLine(t *testing.T) {
	const ghp = "ghp_1234567890abcdefghijklmnopqrstuvwxyz"
	for _, c := range []struct {
		line   string
		source bool
		want   string
		n      int
	}{
		// Configuration: the whole value goes, a passphrase and a comment included.
		{"  password: hunter2hunter2", false, "  password: ***", 1},
		{"  password: hunter2 and more\r", false, "  password: ***\r", 1},
		{"DB_PASS=hunter2$x&y", false, "DB_PASS=***", 1},
		{"- api-key: abcdef # note", false, "- api-key: ***", 1},
		{`  "secret": "hunter2hunter2",`, false, `  "secret": ***,`, 1},
		{`url: host=x password=hunter2 user=y`, false, `url: host=x password=*** user=y`, 1},
		// Code: a quoted value goes, everything else stays.
		{`	token := "hunter2 hunter2"; run()`, true, `	token := ***; run()`, 1},
		{`	cfg.Password = "a\"bcdef" + tail()`, true, `	cfg.Password = *** + tail()`, 1},
		{"	secret := `hunter2hunter2", true, "	secret := ***", 1},
		{`	if token == "hunter2" && apiKey != "hunter3" {`, true, `	if token == *** && apiKey != *** {`, 2},
		{`	req.Header.Set("Authorization", "Bearer abcdefghijklmnop1234")`, true, `	req.Header.Set("Authorization", "Bearer ***")`, 1},
		{`	token := newToken(ctx, user)`, true, `	token := newToken(ctx, user)`, 0},
		{`	Token: req.Token,`, true, `	Token: req.Token,`, 0},
		{`	password: String!`, true, `	password: String!`, 0},
		{`	call(token=self.token2)`, true, `	call(token=self.token2)`, 0},
		// No value to hide.
		{"  password: ${DB_PASSWORD}", false, "  password: ${DB_PASSWORD}", 0},
		{`  password: "${DB_PASSWORD}"`, false, `  password: "${DB_PASSWORD}"`, 0},
		{`  password: ""`, false, `  password: ""`, 0},
		{"  keyPrefix: session:user:", false, "  keyPrefix: session:user:", 0},
		// A known shape is left for the egress pass to refuse.
		{"  token: " + ghp, false, "  token: " + ghp, 0},
		{"password: https://ci:hunter2@git.example.test/x", false, "password: https://ci:hunter2@git.example.test/x", 0},
	} {
		if got, n := hideLine(c.line, c.source); got != c.want || n != c.n {
			t.Errorf("%q (source %t): %q with %d hidden, want %q with %d", c.line, c.source, got, n, c.want, c.n)
		}
	}
	for _, body := range []string{"-----BEGIN ENCRYPTED PRIVATE KEY-----\n", "-----BEGIN PGP PRIVATE KEY BLOCK-----\n", "+-----BEGIN RSA PRIVATE KEY-----\n", "  password: hunter2hunter2\n"} {
		if _, _, err := Screen(openPolicy(), Target{Provider: "anthropic"}, packetOf(repoPart("src/a.md", body))); err == nil {
			t.Errorf("%q was sent; the egress pass must refuse it", body)
		}
	}
	for _, body := range []string{"  password: ***\n", "  \"secret\": ***,\n", "  token: ***}));\n"} {
		if _, v, err := Screen(openPolicy(), Target{Provider: "anthropic"}, packetOf(repoPart("src/a.md", body))); err != nil {
			t.Errorf("%q was refused after its value was hidden: %s", body, v.Rule)
		}
	}
}

// TC-1541
func TestHideInFiles(t *testing.T) {
	files := []ghFile{
		{Filename: "deploy/app.yaml", Status: "modified", Patch: "@@ -10,3 +20,4 @@ password: hunter2hunter2\n   password: hunter2aaaa\n-  secret: hunter2bbbb\n+  secret: hunter2cccc\n+  name: x\n@@ -50,1 +61,2 @@\n   a: b\n+  token: hunter2dddd\n\\ No newline at end of file"},
		{Filename: "a.bin", Status: "added"},
	}
	before := files[0].Patch
	out, n, added := hideInFiles(files)
	if strings.Contains(out[0].Patch, "hunter2") {
		t.Errorf("a value stayed: %q", out[0].Patch)
	}
	if n != 5 || !reflect.DeepEqual(added, []string{"deploy/app.yaml:21", "deploy/app.yaml:62"}) {
		t.Errorf("%d hidden, added at %v; want 5 and lines 21 and 62", n, added)
	}
	if !reflect.DeepEqual(patchLines(out[0].Patch), patchLines(before)) {
		t.Error("hiding moved the lines of the patch")
	}
	if files[0].Patch != before {
		t.Error("the caller's files were changed")
	}
}

// TC-1542
func TestAReviewReadsNoPasswordAndSaysThatOneWasAdded(t *testing.T) {
	// An unchanged or added password no longer blocks the review; a known token still does (TC-1246).
	e, g := newReviewEnv(t)
	g.add, g.pr.ChangedFiles = "\n+password := \"hunter2hunter2\"", 1
	if code, body, _ := e.post(t, "notifications"); code != 200 || !strings.Contains(plainText(body), "started") {
		t.Fatalf("answered %d: %.200s", code, plainText(body))
	}
	var pc prContext
	for _, c := range e.cards(t) {
		pc, _ = e.srv.flow.ctx.get(c.DedupKey)
	}
	if pc.Hidden == 0 || strings.Contains(pc.Diff, "hunter2") {
		t.Errorf("%d value(s) hidden; the diff still holds one: %t", pc.Hidden, strings.Contains(pc.Diff, "hunter2"))
	}
	if len(pc.HiddenAdded) == 0 || pc.Whole {
		t.Errorf("added at %v, whole %t; a change with a hidden added line must not count as read whole, or its review could be clean", pc.HiddenAdded, pc.Whole)
	}

	// The review names the place, and the product's recipient is told, without the AI's help.
	ge := newGapEnv(t)
	pc, _ = ge.rv.cache.get(ge.card.DedupKey)
	pc.Hidden, pc.HiddenAdded = 2, []string{"deploy/app.yaml:21"}
	ge.rv.cache.put(ge.card.DedupKey, pc)
	parts := prPacketParts(ge.rv.cache, ge.card)
	found := false
	for _, p := range parts {
		found = found || p.Path == hiddenPartPath && strings.Contains(p.Body, "2 value(s)")
	}
	if !found {
		t.Error("the reviewer is not told that values were hidden")
	}
	ge.run("medium", goodFinding)
	if len(ge.fp.posted) != 1 || !strings.Contains(ge.fp.posted[0], "looks like a password: `deploy/app.yaml:21`") {
		t.Errorf("the review does not name the place: %.400q", ge.fp.posted)
	}
	if !strings.Contains(strings.Join(ge.told, "\n"), "adds a value that looks like a password: deploy/app.yaml:21") {
		t.Errorf("nobody was told: %v", ge.told)
	}
	// A review may show the right way to write it.
	if screenBody("password: ${DB_PASSWORD}") || !screenBody("password: ${DB_PASSWORD}\nsecret: hunter2hunter2") {
		t.Error("the screen on a posted review must let a variable's name through and nothing else")
	}
	if hiddenLine("en", nil) != "" || !strings.Contains(hiddenLine("id", make([]string, 7)), "(+2)") {
		t.Error("the line about added values is wrong")
	}
}
