package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// The boot's schema apply (D-144): one request per file, and the one-by-one path
// only for a file the server refuses.

type sentDDL struct{ language, text string }

// ddlServer records every command and lets refuse answer some of them with a detail.
func ddlServer(t *testing.T, refuse func(sentDDL) string) (*Arcade, *[]sentDDL) {
	t.Helper()
	sent := &[]sentDDL{}
	return testArcade(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Language, Command string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		if strings.HasPrefix(r.URL.Path, "/api/v1/command/") {
			d := sentDDL{body.Language, body.Command}
			*sent = append(*sent, d)
			if detail := refuse(d); detail != "" {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "Cannot execute command", "detail": detail})
				return
			}
		}
		_, _ = w.Write([]byte(`{"result":[]}`))
	}), sent
}

func embeddedDDL(t *testing.T) (names []string, stmts map[string][]string, total int) {
	t.Helper()
	names, err := schemaFiles()
	if err != nil {
		t.Fatal(err)
	}
	stmts = map[string][]string{}
	for _, n := range names {
		raw, err := schemaFS.ReadFile("schema/" + n)
		if err != nil {
			t.Fatal(err)
		}
		stmts[n] = splitStatements(string(raw))
		total += len(stmts[n])
	}
	return names, stmts, total
}

func TestABootSendsEachSchemaFileAsOneScript(t *testing.T) {
	names, stmts, total := embeddedDDL(t)
	arc, sent := ddlServer(t, func(sentDDL) string { return "" })
	applied, present, err := arc.ApplySchema(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(*sent) != len(names) {
		t.Fatalf("the boot sent %d requests for %d schema files; want one each", len(*sent), len(names))
	}
	for i, n := range names {
		got := (*sent)[i]
		if got.language != "sqlscript" || strings.Join(splitStatements(got.text), "\n") != strings.Join(stmts[n], "\n") {
			t.Errorf("request %d (%s) is not the whole of %s in order", i, got.language, n)
		}
	}
	if applied != total || present != 0 {
		t.Errorf("counted %d applied and %d present; want %d and 0", applied, present, total)
	}
}

func TestARefusedSchemaScriptIsSentStatementByStatement(t *testing.T) {
	names, stmts, total := embeddedDDL(t)
	bad := stmts[names[1]]
	arc, sent := ddlServer(t, func(d sentDDL) string {
		if d.language == "sqlscript" && strings.HasPrefix(d.text, bad[0]+";") || d.text == bad[0] {
			return "Type 'X' already exists"
		}
		return ""
	})
	applied, present, err := arc.ApplySchema(t.Context())
	if err != nil {
		t.Fatalf("an already-exists answer stopped the boot: %v", err)
	}
	if want := len(names) + len(bad); len(*sent) != want {
		t.Errorf("sent %d requests; want %d: a script per file and the refused file's %d statements", len(*sent), want, len(bad))
	}
	if applied != total-1 || present != 1 {
		t.Errorf("counted %d applied and %d present; want %d and 1", applied, present, total-1)
	}
}

func TestABrokenSchemaStatementStopsTheBootAndIsNamed(t *testing.T) {
	names, stmts, _ := embeddedDDL(t)
	broken := stmts[names[2]][1]
	arc, sent := ddlServer(t, func(d sentDDL) string {
		if strings.Contains(d.text, broken) {
			return "No enum constant"
		}
		return ""
	})
	_, _, err := arc.ApplySchema(t.Context())
	if err == nil {
		t.Fatal("a statement the server refuses did not stop the boot")
	}
	if !strings.Contains(err.Error(), names[2]) || !strings.Contains(err.Error(), "No enum constant") {
		t.Errorf("the error %q does not name the file and the server's reason", err)
	}
	if last := (*sent)[len(*sent)-1]; last.text != broken {
		t.Errorf("the boot went on after the broken statement: last sent %.80q", last.text)
	}
}
