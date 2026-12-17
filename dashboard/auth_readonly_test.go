package main

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testReadOnlyEmail = "read-only@example.test"

func TestTheUsersFileRoleSuffix(t *testing.T) {
	hash := testHashLine()
	var logs []string
	parse := func(lines ...string) map[string]*account {
		return parseUsers(strings.NewReader(strings.Join(lines, "\n")), func(f string, args ...any) {
			logs = append(logs, fmt.Sprintf(f, args...))
		})
	}
	plain := "plain@example.test:" + hash
	marked := testReadOnlyEmail + ":" + hash + ":read-only"
	accounts := parse(plain, marked+" ")
	full, ro := accounts["plain@example.test"], accounts[testReadOnlyEmail]
	if full == nil || full.readOnly || full.fp != "fe77f3b33ffc9a41" {
		t.Fatal("the plain fixture must keep its original role and fingerprint")
	}
	if ro == nil || !ro.readOnly || ro.fp == full.fp {
		t.Fatal("the marked fixture must be read-only and have a different fingerprint")
	}

	for _, suffix := range []string{":readonly", ":read-only:x", ":admin", ":", ":READ-ONLY", " :read-only", ": read-only"} {
		logs = nil
		if got := parse(plain + suffix); len(got) != 0 {
			t.Errorf("accepted invalid suffix %q", suffix)
		}
		if len(logs) != 1 || logs[0] != "auth: users file line 1: unknown role suffix (skipped)" {
			t.Errorf("suffix %q: expected one line-number-only role error, got %d log messages", suffix, len(logs))
		}
	}

	other, err := hashWith("other", []byte("another-salt-123"), pbkdf2MinIter)
	if err != nil {
		t.Fatal(err)
	}
	for _, suffixes := range [][2]string{{"", ":read-only"}, {":read-only", ""}} {
		acc := parse("plain@example.test:"+hash+suffixes[0], "PLAIN@example.test:"+other+suffixes[1])["plain@example.test"]
		if acc == nil || !acc.readOnly || acc.fp != ro.fp || !acc.verify(testPassword) {
			t.Errorf("duplicate roles %q must keep the first hash and the read-only role", suffixes)
		}
	}

	unmarked := newAuthority(parse(testReadOnlyEmail+":"+hash), testKey, testLabel)
	restricted := newAuthority(parse(marked), testKey, testLabel)
	exp := time.Now().Add(time.Hour)
	if _, _, ok := unmarked.verify(restricted.sign(testReadOnlyEmail, exp)); ok {
		t.Error("removing the role accepted a read-only session")
	}
	if _, _, ok := restricted.verify(unmarked.sign(testReadOnlyEmail, exp)); ok {
		t.Error("adding the role accepted a session issued before the role change")
	}
}

func readOnlyTestServer(t *testing.T) *server {
	t.Helper()
	s, _ := newTestServer(t)
	file := testEmail + ":" + testHashLine() + "\n" + testReadOnlyEmail + ":" + testHashLine() + ":read-only"
	accounts := parseUsers(strings.NewReader(file), func(f string, args ...any) { t.Errorf(f, args...) })
	s.auth = newAuthority(accounts, testKey, testLabel)
	return s
}

func TestAReadOnlySessionCannotWrite(t *testing.T) {
	s := readOnlyTestServer(t)
	routes := s.routes()
	const exemption = "POST /ui/notices/seen"
	if !maps.Equal(readOnlyMayPost, map[string]bool{exemption: true}) {
		t.Fatal("the only read-only exemption must be POST /ui/notices/seen")
	}
	ro, full := s.auth.cookie(testReadOnlyEmail), s.auth.cookie(testEmail)
	for _, pattern := range s.patterns {
		method, path := samplePath(pattern)
		if safeMethod(method) || publicPatterns[pattern] || s.bearer[pattern] {
			continue
		}
		t.Run(pattern, func(t *testing.T) {
			for _, htmx := range []bool{false, true} {
				request := func(cookie *http.Cookie) *httptest.ResponseRecorder {
					r := httptest.NewRequest(method, path, nil)
					r.AddCookie(cookie)
					if htmx {
						r.Header.Set("HX-Request", "true")
					}
					w := httptest.NewRecorder()
					routes.ServeHTTP(w, r)
					return w
				}
				w := request(ro)
				if pattern == exemption {
					if w.Code == http.StatusForbidden || w.Result().Cookies() == nil {
						t.Errorf("read mark returned %d or set no cookie, want a browser read mark", w.Code)
					}
				} else {
					wantType := "application/json"
					if htmx {
						wantType = "text/html"
					}
					if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), msgReadOnly) ||
						!strings.HasPrefix(w.Result().Header.Get("Content-Type"), wantType) {
						t.Errorf("htmx=%t: got status %d and type %q, want 403 %s with the read-only message", htmx, w.Code, w.Result().Header.Get("Content-Type"), wantType)
					}
				}
				if w := request(full); strings.Contains(w.Body.String(), msgReadOnly) {
					t.Errorf("htmx=%t: a normal session got the read-only message", htmx)
				}
			}
		})
	}
}

func TestAReadOnlyAccountCanSignInAndOut(t *testing.T) {
	s := readOnlyTestServer(t)
	w := login(t, s, testReadOnlyEmail, testPassword)
	cookie := sessionCookie(w)
	if w.Code != http.StatusOK || cookie == nil {
		t.Fatalf("read-only login returned %d or omitted the session cookie", w.Code)
	}
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodOptions} {
		w := do(t, s, method, "/products", nil, cookie)
		if w.Code == http.StatusUnauthorized || w.Code == http.StatusForbidden ||
			(method == http.MethodGet && w.Code != http.StatusOK) {
			t.Errorf("%s /products returned %d, want a read request allowed by the gate", method, w.Code)
		}
	}
	s.api = newAPIConfig(tokAdmin, tokQA, tokOut, "p-1")
	if w := do(t, s, "GET", "/v1/products", nil, cookie); w.Code != http.StatusUnauthorized {
		t.Errorf("the read-only cookie without a bearer got %d, want 401", w.Code)
	}
	if w := do(t, s, "POST", "/auth/logout", nil, cookie); w.Code != http.StatusOK {
		t.Errorf("read-only logout returned %d, want 200", w.Code)
	} else if cleared := sessionCookie(w); cleared == nil || cleared.MaxAge >= 0 {
		t.Error("logout did not clear the session cookie")
	}
}

func TestAReadOnlyAddressInTheAdminListIsCounted(t *testing.T) {
	const other = "other@example.test"
	admins := filepath.Join(t.TempDir(), "admins")
	if err := os.WriteFile(admins, []byte("# admins\nREAD-ONLY@example.test\n"+testEmail+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GAOS_AUTOFIX_ADMINS", admins)
	s := readOnlyTestServer(t)
	file := other + ":" + testHashLine() + ":read-only"
	for email, account := range parseUsers(strings.NewReader(file), func(f string, args ...any) { t.Errorf(f, args...) }) {
		s.auth.accounts[email] = account
	}
	n, overlap := readOnlyAccountCounts(s.auth.accounts)
	if n != 2 || overlap != 1 {
		t.Fatalf("counted (%d, %d), want (2, 1)", n, overlap)
	}
	if line := readOnlyStartupLine(n, overlap); line != "auth: 2 read-only back-office account(s), 1 also listed as auto-fix admins" {
		t.Error("the startup log must contain only the two counts, without addresses")
	}
}
