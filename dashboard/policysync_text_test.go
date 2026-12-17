package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// psSampleDelta is synthetic: invented names, one apostrophe and one ampersand to exercise the
// html.escape port.
func psSampleDelta() psDelta {
	return psDelta{
		ExternalID: "GO-209:3", PolicyID: "GO-209", Severity: "high",
		Verifiers: []psVerifier{
			{DisplayName: "Lead Sintetis", Role: "Lead", VerifiedAtWIB: "2026-12-17 10:00 WIB", Note: "Sudah dicek & disetujui"},
			{DisplayName: "O'Brien Contoh", Role: "Head", VerifiedAtWIB: "2026-12-17 11:30 WIB"},
		},
	}
}

const psFixtureIndex = `{
  "version": "1.3.0",
  "total": 2,
  "policies": [
    {
      "id": "GO-208",
      "series": "GO-200",
      "title": "Variable Shadowing",
      "severity": "should-fix",
      "scope": [
        "**/*.go"
      ],
      "source_file": "policies/200-general-go.md",
      "docs_path": "kebijakan-golang/konvensi-umum-go.html",
      "docs_anchor": "go-208",
      "violation_severity": "critical",
      "verifiers": []
    },
    {
      "id": "GO-209",
      "series": "GO-200",
      "title": "KISS Principle <Keep It Simple>",
      "severity": "should-fix",
      "scope": [
        "All Go repos",
        "**/*.go"
      ],
      "source_file": "policies/200-general-go.md",
      "docs_path": "kebijakan-golang/konvensi-umum-go.html",
      "docs_anchor": "go-209",
      "violation_severity": "medium",
      "verifiers": [],
      "examples": "go:\n// ok → é"
    }
  ]
}
`

const psFixtureMD = "## GO-208 — Variable Shadowing\n\n- **Severity:** `should-fix`\n- **Violation Severity:** `critical`\n- **Verifiers:** _Unverified_\n- **Scope:** all\n\n---\n\n## GO-209 — KISS\n\n- **Severity:** `should-fix`\n- **Violation Severity:** `medium`\n- **Verifiers:** _Unverified_\n- **Scope:** all\n\n### Rule\n\nKeep it simple.\n"

const psFixtureReadme = "# Policies\n\n| ID | Title | Severity | Violation Severity | Verifiers | Primary Scope | Source |\n|---|---|---|---|---|---|---|\n| `GO-208` | Variable Shadowing | `should-fix` | `critical` | _Unverified_ | All Go repos | [200-general-go.md](200-general-go.md#go-208) |\n| `GO-209` | KISS | `should-fix` | `medium` | _Unverified_ | All Go repos | [200-general-go.md](200-general-go.md#go-209) |\n"

const psFixturePage = `<main class="doc">
  <h2 id="go-208">GO-208 — Shadowing</h2>
  <p><strong>Severity:</strong> should-fix</p>
  <div class="policy-gov" data-policy="GO-208" data-violation-severity="critical"><span class="gov-item">keep me</span></div>
  <h2 id="go-209">GO-209 — KISS</h2>
  <p><strong>Severity:</strong> should-fix</p>
  <div class="policy-gov" data-policy="GO-209" data-violation-severity="medium"><span class="gov-item">old</span></div>
  <p>after</p>
</main>
`

const psFixtureIkhtisar = `<tbody id="policy-list">
      <tr data-policy-row="GO-208" data-tags="go-208 keep"><td>keep</td></tr>
      <tr data-policy-row="GO-209" data-tags="old"><td>old</td></tr>
    </tbody>
`

func psFixtureRead(files map[string]string) func(string) (string, bool, error) {
	return func(p string) (string, bool, error) {
		v, ok := files[p]
		return v, ok, nil
	}
}

// TestPolicySyncTextTransform: the Go port edits exactly the target policy's lines, in the script's
// byte form, and applying the same delta again changes nothing (TC-1152).
func TestPolicySyncTextTransform(t *testing.T) {
	d := psSampleDelta()
	policy := map[string]string{"policies/index.json": psFixtureIndex, "policies/200-general-go.md": psFixtureMD, "policies/README.md": psFixtureReadme}
	plan, err := planPolicyRepo(psFixtureRead(policy), d)
	if err != nil {
		t.Fatalf("planPolicyRepo: %v", err)
	}
	if len(plan.Changes) != 3 {
		t.Fatalf("expected 3 changed files, got %d", len(plan.Changes))
	}
	got := map[string]string{}
	for _, c := range plan.Changes {
		got[c.Path] = c.New
	}
	if !strings.Contains(got["policies/index.json"], `"violation_severity": "high",
      "verifiers": [
        {
          "display_name": "Lead Sintetis",
          "role": "Lead",
          "verified_at_wib": "2026-12-17 10:00 WIB",
          "note": "Sudah dicek & disetujui"
        },`) || !strings.Contains(got["policies/index.json"], "// ok → é") {
		t.Errorf("index.json not in the json.dumps(indent=2, ensure_ascii=False) form:\n%s", got["policies/index.json"])
	}
	if !strings.Contains(got["policies/200-general-go.md"], "- **Violation Severity:** `high`\n- **Verifiers:** Lead Sintetis (Lead, 2026-12-17 10:00 WIB); O'Brien Contoh (Head, 2026-12-17 11:30 WIB)\n- **Scope:** all\n\n### Rule") {
		t.Errorf("markdown section wrong:\n%s", got["policies/200-general-go.md"])
	}
	if !strings.Contains(got["policies/200-general-go.md"], "- **Violation Severity:** `critical`\n- **Verifiers:** _Unverified_\n") {
		t.Errorf("GO-208's section must be untouched")
	}
	if !strings.Contains(got["policies/README.md"], "| `GO-209` | KISS | `should-fix` | `high` | Lead Sintetis (Lead, 2026-12-17 10:00 WIB); O'Brien Contoh (Head, 2026-12-17 11:30 WIB) | All Go repos | [200-general-go.md]") ||
		!strings.Contains(got["policies/README.md"], "| `GO-208` | Variable Shadowing | `should-fix` | `critical` | _Unverified_ |") {
		t.Errorf("README rows wrong:\n%s", got["policies/README.md"])
	}

	// docs side, from the catalog this plan produced
	docs := map[string]string{docsCatalogPath: psFixtureIndex, "docs/kebijakan-golang/konvensi-umum-go.html": psFixturePage, docsIkhtisarPath: psFixtureIkhtisar}
	dplan, err := planDocsRepo(psFixtureRead(docs), d)
	if err != nil {
		t.Fatalf("planDocsRepo: %v", err)
	}
	if dplan.Catalog != plan.Catalog {
		t.Errorf("the bundled catalog must equal the policy repository's index")
	}
	dg := map[string]string{}
	for _, c := range dplan.Changes {
		dg[c.Path] = c.New
	}
	page := dg["docs/kebijakan-golang/konvensi-umum-go.html"]
	if !strings.Contains(page, `data-policy="GO-209" data-violation-severity="high"><span class="gov-item"><span class="gov-label">Violation Severity:</span> <span class="sev-pill sev-high" data-gov-severity>high</span></span>`) ||
		!strings.Contains(page, `<span class="verifier-chip" title="Sudah dicek &amp; disetujui"><strong>Lead Sintetis</strong> <span class="gov-role">Lead</span> · 2026-12-17 10:00 WIB</span> <span class="verifier-chip"><strong>O&#x27;Brien Contoh</strong>`) ||
		!strings.Contains(page, `keep me`) || !strings.Contains(page, "<p>after</p>") {
		t.Errorf("docs page block wrong:\n%s", page)
	}
	row := dg[docsIkhtisarPath]
	if !strings.Contains(row, `<tr data-policy-row="GO-209" data-tags="go-209 go-200 should-fix high lead sintetis o&#x27;brien contoh all go repos **/*.go kiss principle &lt;keep it simple&gt;">`) ||
		!strings.Contains(row, `<td>KISS Principle &lt;Keep It Simple&gt;</td>`) ||
		!strings.Contains(row, `<td><code>All Go repos</code>, <code>**/*.go</code></td></tr>`) ||
		!strings.Contains(row, `<tr data-policy-row="GO-208" data-tags="go-208 keep"><td>keep</td></tr>`) {
		t.Errorf("ikhtisar row wrong:\n%s", row)
	}

	// idempotent: feed the outputs back in, nothing changes
	again, err := planPolicyRepo(psFixtureRead(got), d)
	if err != nil || len(again.Changes) != 0 {
		t.Errorf("a second apply must be a no-op, got %d changes, err %v", len(again.Changes), err)
	}
	dgAll := map[string]string{docsCatalogPath: dplan.Catalog, "docs/kebijakan-golang/konvensi-umum-go.html": page, docsIkhtisarPath: row}
	if again, err := planDocsRepo(psFixtureRead(dgAll), d); err != nil || len(again.Changes) != 0 {
		t.Errorf("a second docs apply must be a no-op, got %d changes, err %v", len(again.Changes), err)
	}

	// a catalog that is not in the canonical form is refused, never reformatted
	bad := strings.Replace(psFixtureIndex, "  \"total\": 2,", "  \"total\":   2,", 1)
	if _, err := planPolicyRepo(psFixtureRead(map[string]string{"policies/index.json": bad, "policies/200-general-go.md": psFixtureMD, "policies/README.md": psFixtureReadme}), d); err == nil {
		t.Errorf("a non-canonical index.json must be refused")
	}
	// an unknown policy is refused
	d2 := d
	d2.PolicyID, d2.ExternalID = "GO-999", "GO-999:1"
	if _, err := planPolicyRepo(psFixtureRead(policy), d2); err == nil {
		t.Errorf("an unknown policy must be refused")
	}
}

// TestPolicySyncParityGate: a change that reaches outside the policy's own lines is refused
// (TC-1153).
func TestPolicySyncParityGate(t *testing.T) {
	d := psSampleDelta()
	sp := psSpan{lo: 10, hi: 20}
	old := strings.Repeat("a", 30)
	if !onlyWithin(old, old[:10]+"XXXX"+old[20:], sp) {
		t.Errorf("a change inside the span must pass")
	}
	if onlyWithin(old, old[:5]+"X"+old[6:], sp) || onlyWithin(old, old+"tail", sp) {
		t.Errorf("a change outside the span must be refused")
	}
	p := psPlan{Changes: []psChange{{Path: "policies/200-general-go.md", Old: psFixtureMD, New: strings.Replace(psFixtureMD, "Keep it simple.", "Keep it simple!", 1), Span: &psSpan{0, 10}}}}
	if err := gatePlan(p, d); err == nil {
		t.Errorf("gatePlan must refuse an edit outside the span")
	}
	// the severity the plan wrote must agree with the delta
	newMD, sp2, err := applyMarkdown(psFixtureMD, d)
	if err != nil {
		t.Fatal(err)
	}
	wrong := d
	wrong.Severity = "low"
	if err := gatePlan(psPlan{Changes: []psChange{{Path: "policies/200-general-go.md", Old: psFixtureMD, New: newMD, Span: &sp2}}}, wrong); err == nil {
		t.Errorf("gatePlan must refuse a Markdown severity that disagrees with the delta")
	}
}

// TestPolicySyncParityWithScript runs the real apply-policy-meta.py over copies of the two real
// repositories and requires the Go port to produce the same bytes. It skips unless python3 and both
// checkouts are given (GAOS_PARITY_POLICY_DIR, GAOS_PARITY_DOCS_DIR, and GAOS_PARITY_DOCS_ENV, the name of the variable through which the script finds the docs checkout) (TC-1154).
func TestPolicySyncParityWithScript(t *testing.T) {
	polDir, docDir, docsEnv := os.Getenv("GAOS_PARITY_POLICY_DIR"), os.Getenv("GAOS_PARITY_DOCS_DIR"), os.Getenv("GAOS_PARITY_DOCS_ENV")
	py, err := exec.LookPath("python3")
	if polDir == "" || docDir == "" || docsEnv == "" || err != nil {
		t.Skip("python3 or the two checkouts are not available")
	}
	tmp := t.TempDir()
	for src, dst := range map[string]string{polDir: "golang-coding-policy", docDir: "docs-repo"} {
		if out, err := exec.Command("cp", "-r", src, filepath.Join(tmp, dst)).CombinedOutput(); err != nil {
			t.Skipf("cannot copy %s: %s", src, out)
		}
	}
	d := psSampleDelta()
	d.PolicyID, d.ExternalID = "GO-209", "GO-209:9"
	type pv struct {
		DisplayName   string `json:"display_name"`
		Role          string `json:"role"`
		VerifiedAtWIB string `json:"verified_at_wib"`
		Note          string `json:"note"`
	}
	var vs []pv
	for _, v := range d.Verifiers {
		vs = append(vs, pv{v.DisplayName, v.Role, v.VerifiedAtWIB, v.Note})
	}
	// a struct, not a map: the script keeps the key order it is given, and the port writes the order above
	payload, _ := json.Marshal(struct {
		PolicyID  string `json:"policy_id"`
		Severity  string `json:"violation_severity"`
		Verifiers []pv   `json:"verifiers"`
	}{d.PolicyID, d.Severity, vs})
	in := filepath.Join(tmp, "delta.json")
	if err := os.WriteFile(in, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	read := func(root string) func(string) (string, bool, error) {
		return func(p string) (string, bool, error) {
			b, err := os.ReadFile(filepath.Join(tmp, root, p))
			if os.IsNotExist(err) {
				return "", false, nil
			}
			return string(b), err == nil, err
		}
	}
	pp, err := planPolicyRepo(read("golang-coding-policy"), d)
	if err != nil {
		t.Fatalf("policy plan: %v", err)
	}
	dp, err := planDocsRepo(read("docs-repo"), d)
	if err != nil {
		t.Fatalf("docs plan: %v", err)
	}
	cmd := exec.Command(py, "scripts/apply-policy-meta.py", "--input", in, "--sync-docs")
	cmd.Dir = filepath.Join(tmp, "golang-coding-policy")
	cmd.Env = append(os.Environ(), docsEnv+"="+filepath.Join(tmp, "docs-repo"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("script failed: %s", out)
	}
	check := func(root string, plan psPlan) {
		for _, c := range plan.Changes {
			b, err := os.ReadFile(filepath.Join(tmp, root, c.Path))
			if err != nil {
				t.Fatal(err)
			}
			if string(b) != c.New {
				i := 0
				for i < len(b) && i < len(c.New) && b[i] == c.New[i] {
					i++
				}
				lo := max(i-60, 0)
				t.Errorf("%s/%s differs from the script's output at byte %d: script %q vs port %q", root, c.Path, i, b[lo:min(i+60, len(b))], c.New[lo:min(i+60, len(c.New))])
			}
		}
	}
	check("golang-coding-policy", pp)
	check("docs-repo", dp)
}
