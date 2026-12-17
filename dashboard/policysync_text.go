package main

// The byte-exact half of the policy-sync worker (docs/designs/policy-sync-worker.md §4): a Go port of
// the subset of golang-coding-policy/scripts/apply-policy-meta.py that one policy's governance delta
// needs -- violation_severity and verifiers[] -- across policies/index.json, the policy's Markdown
// section, policies/README.md and, in the docs repository, the policy's page block, its ikhtisar row
// and the bundled catalog copy. Nothing here touches the network or the disk: strings in, strings out,
// so every transformation is a golden test.
//
// The port keeps the script's output byte for byte (Python's json.dumps(indent=2, ensure_ascii=False),
// html.escape, the section regexps) and changes one thing on purpose: it rewrites ONLY the target
// policy's lines, where the script rewrites every policy (a no-op for lines already in canonical form).

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

// psVerifier is one verifier as the index stores it (snake_case keys, in this order).
type psVerifier struct {
	DisplayName   string `json:"displayName"`
	Role          string `json:"role"`
	VerifiedAtWIB string `json:"verifiedAtWib"`
	Note          string `json:"note"`
}

// psDelta is the validated policy event a card carries (TaskRecord.PolicyDelta, as JSON).
type psDelta struct {
	ExternalID  string       `json:"externalId"`
	PolicyID    string       `json:"policyId"`
	Severity    string       `json:"severity"`
	Verifiers   []psVerifier `json:"verifiers"`
	EditedBy    psVerifier   `json:"editedBy"`
	EditedAtWIB string       `json:"editedAtWib"`
}

func parsePSDelta(raw string) (psDelta, error) {
	var d psDelta
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return d, errors.New("the card carries no readable policy delta")
	}
	if !policyIDPattern.MatchString(d.PolicyID) || !strings.HasPrefix(d.ExternalID, d.PolicyID+":") {
		return d, errors.New("the policy delta names no valid policy")
	}
	switch d.Severity {
	case "critical", "high", "medium", "low":
	default:
		return d, errors.New("the policy delta carries an invalid violation severity")
	}
	return d, nil
}

// ---------------------------------------------------------------- order-preserving JSON

// pjNode is a JSON value that remembers its object key order, so a document can be read, changed in
// one place and written back exactly as Python's json.dumps(indent=2, ensure_ascii=False) would.
type pjNode struct {
	kind byte // 'o' object, 'a' array, 's' string, 'n' number, 'b' bool, 'z' null
	s    string
	arr  []*pjNode
	keys []string
	vals []*pjNode
}

func pjParse(raw []byte) (*pjNode, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	n, err := pjRead(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing data after the JSON document")
	}
	return n, nil
}

func pjRead(dec *json.Decoder) (*pjNode, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch v := tok.(type) {
	case json.Delim:
		if v == '{' {
			n := &pjNode{kind: 'o'}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, ok := kt.(string)
				if !ok {
					return nil, errors.New("bad object key")
				}
				val, err := pjRead(dec)
				if err != nil {
					return nil, err
				}
				n.keys = append(n.keys, k)
				n.vals = append(n.vals, val)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return n, nil
		}
		n := &pjNode{kind: 'a'}
		for dec.More() {
			val, err := pjRead(dec)
			if err != nil {
				return nil, err
			}
			n.arr = append(n.arr, val)
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		return n, nil
	case string:
		return &pjNode{kind: 's', s: v}, nil
	case json.Number:
		return &pjNode{kind: 'n', s: v.String()}, nil
	case bool:
		if v {
			return &pjNode{kind: 'b', s: "true"}, nil
		}
		return &pjNode{kind: 'b', s: "false"}, nil
	case nil:
		return &pjNode{kind: 'z', s: "null"}, nil
	}
	return nil, errors.New("unexpected JSON token")
}

func (n *pjNode) get(key string) *pjNode {
	for i, k := range n.keys {
		if k == key {
			return n.vals[i]
		}
	}
	return nil
}

// set replaces a key's value in place, or appends the key (Python's dict assignment).
func (n *pjNode) set(key string, v *pjNode) {
	for i, k := range n.keys {
		if k == key {
			n.vals[i] = v
			return
		}
	}
	n.keys = append(n.keys, key)
	n.vals = append(n.vals, v)
}

func (n *pjNode) str(key string) string {
	if v := n.get(key); v != nil && v.kind == 's' {
		return v.s
	}
	return ""
}

func (n *pjNode) strList(key string) []string {
	v := n.get(key)
	if v == nil || v.kind != 'a' {
		return nil
	}
	out := make([]string, 0, len(v.arr))
	for _, e := range v.arr {
		out = append(out, e.s)
	}
	return out
}

// pjString is Python's json encoder for a str with ensure_ascii=False: only the quote, the backslash
// and the C0 controls are escaped; everything else, including non-ASCII and "/", is written as is.
func pjString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if r < 0x20 {
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}

func (n *pjNode) write(b *strings.Builder, depth int) {
	pad := strings.Repeat("  ", depth+1)
	end := strings.Repeat("  ", depth)
	switch n.kind {
	case 'o':
		if len(n.keys) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for i, k := range n.keys {
			if i > 0 {
				b.WriteString(",\n")
			}
			b.WriteString(pad)
			pjString(b, k)
			b.WriteString(": ")
			n.vals[i].write(b, depth+1)
		}
		b.WriteString("\n" + end + "}")
	case 'a':
		if len(n.arr) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteString("[\n")
		for i, e := range n.arr {
			if i > 0 {
				b.WriteString(",\n")
			}
			b.WriteString(pad)
			e.write(b, depth+1)
		}
		b.WriteString("\n" + end + "]")
	case 's':
		pjString(b, n.s)
	default:
		b.WriteString(n.s)
	}
}

// pjEncode is json.dumps(doc, indent=2, ensure_ascii=False) + "\n".
func pjEncode(n *pjNode) string {
	var b strings.Builder
	n.write(&b, 0)
	b.WriteByte('\n')
	return b.String()
}

func pjStr(s string) *pjNode { return &pjNode{kind: 's', s: s} }

// ---------------------------------------------------------------- Python formatting helpers

// pyEscape is Python's html.escape(s, quote=True): the apostrophe is &#x27;, which Go's
// html.EscapeString spells &#39;.
func pyEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#x27;")
	return r.Replace(s)
}

func verifierName(v psVerifier) string { return v.DisplayName }

// fmtVerifiersMD is format_verifiers_md.
func fmtVerifiersMD(vs []psVerifier) string {
	if len(vs) == 0 {
		return "_Unverified_"
	}
	parts := make([]string, 0, len(vs))
	for _, v := range vs {
		name := verifierName(v)
		if name == "" {
			name = "Unknown"
		}
		switch {
		case v.Role != "" && v.VerifiedAtWIB != "":
			parts = append(parts, fmt.Sprintf("%s (%s, %s)", name, v.Role, v.VerifiedAtWIB))
		case v.VerifiedAtWIB != "":
			parts = append(parts, fmt.Sprintf("%s (%s)", name, v.VerifiedAtWIB))
		default:
			parts = append(parts, name)
		}
	}
	return strings.Join(parts, "; ")
}

// fmtVerifiersHTML is format_verifiers_html.
func fmtVerifiersHTML(vs []psVerifier) string {
	if len(vs) == 0 {
		return `<span class="gov-empty">Belum diverifikasi</span>`
	}
	chips := make([]string, 0, len(vs))
	for _, v := range vs {
		name := verifierName(v)
		if name == "" {
			name = "Unknown"
		}
		name = pyEscape(name)
		ts := pyEscape(v.VerifiedAtWIB)
		role := pyEscape(v.Role)
		titleAttr := ""
		if v.Note != "" {
			titleAttr = ` title="` + pyEscape(v.Note) + `"`
		}
		meta := ""
		if ts != "" {
			meta = " · " + ts
		}
		roleHTML := ""
		if role != "" {
			roleHTML = ` <span class="gov-role">` + role + `</span>`
		}
		chips = append(chips, `<span class="verifier-chip"`+titleAttr+`><strong>`+name+`</strong>`+roleHTML+meta+`</span>`)
	}
	return strings.Join(chips, " ")
}

// ---------------------------------------------------------------- the catalog (index.json)

// psEntry is what the other files need to know about the policy from its catalog entry.
type psEntry struct {
	ID, Series, Title, Severity, ViolationSeverity, SourceFile, DocsPath, DocsAnchor string
	Scope                                                                            []string
}

// applyCatalog reads a catalog (policies/index.json, or the docs repo's bundled copy), applies the
// delta to the policy's entry and returns the new bytes. It refuses a catalog that does not
// re-encode to itself: a file written by anything but Python's json.dumps(indent=2) would be
// reformatted wholesale, which is a diff nobody asked for.
func applyCatalog(old []byte, d psDelta) (string, psEntry, error) {
	root, err := pjParse(old)
	if err != nil {
		return "", psEntry{}, errors.New("the catalog is not valid JSON")
	}
	if pjEncode(root) != string(old) {
		return "", psEntry{}, errors.New("the catalog is not in the canonical json.dumps(indent=2) form")
	}
	list := root.get("policies")
	if list == nil || list.kind != 'a' {
		return "", psEntry{}, errors.New("the catalog has no policies array")
	}
	var target *pjNode
	for _, p := range list.arr {
		if p.kind == 'o' && p.str("id") == d.PolicyID {
			target = p
			break
		}
	}
	if target == nil {
		return "", psEntry{}, fmt.Errorf("%s is not in the catalog", d.PolicyID)
	}
	target.set("violation_severity", pjStr(d.Severity))
	vs := &pjNode{kind: 'a'}
	for _, v := range d.Verifiers {
		o := &pjNode{kind: 'o'}
		o.set("display_name", pjStr(v.DisplayName))
		o.set("role", pjStr(v.Role))
		o.set("verified_at_wib", pjStr(v.VerifiedAtWIB))
		o.set("note", pjStr(v.Note))
		vs.arr = append(vs.arr, o)
	}
	target.set("verifiers", vs)
	e := psEntry{ID: d.PolicyID, Series: target.str("series"), Title: target.str("title"),
		Severity: target.str("severity"), ViolationSeverity: d.Severity, SourceFile: target.str("source_file"),
		DocsPath: target.str("docs_path"), DocsAnchor: target.str("docs_anchor"), Scope: target.strList("scope")}
	if e.SourceFile == "" || e.DocsPath == "" || e.DocsAnchor == "" {
		return "", psEntry{}, fmt.Errorf("%s has no source_file, docs_path or docs_anchor", d.PolicyID)
	}
	return pjEncode(root), e, nil
}

// ---------------------------------------------------------------- Markdown

var (
	reMDHeading = regexp.MustCompile(`(?m)^##\s+(GO-\d{3})\s+—\s+.+$`)
	reMDVSev    = regexp.MustCompile(`(?m)^- \*\*Violation Severity:\*\*.*\n`)
	reMDVer     = regexp.MustCompile(`(?m)^- \*\*Verifiers:\*\*.*\n`)
	reMDSev     = regexp.MustCompile(`(?m)^(- \*\*Severity:\*\*.*\n)`)
)

// psSpan is a half-open byte range of the old text a change is allowed to touch.
type psSpan struct{ lo, hi int }

// mdSection finds the policy's section: from its "## GO-xxx —" heading to the next one (or the end).
func mdSection(text, pid string) (psSpan, bool) {
	locs := reMDHeading.FindAllStringSubmatchIndex(text, -1)
	for i, m := range locs {
		if text[m[2]:m[3]] != pid {
			continue
		}
		hi := len(text)
		if i+1 < len(locs) {
			hi = locs[i+1][0]
		}
		return psSpan{m[0], hi}, true
	}
	return psSpan{}, false
}

// applyMarkdown is update_markdown_file for one policy.
func applyMarkdown(old string, d psDelta) (string, psSpan, error) {
	sp, ok := mdSection(old, d.PolicyID)
	if !ok {
		return "", psSpan{}, fmt.Errorf("%s has no section in its Markdown file", d.PolicyID)
	}
	block := old[sp.lo:sp.hi]
	block = reMDVSev.ReplaceAllString(block, "")
	block = reMDVer.ReplaceAllString(block, "")
	ins := "- **Violation Severity:** `" + d.Severity + "`\n- **Verifiers:** " + fmtVerifiersMD(d.Verifiers) + "\n"
	loc := reMDSev.FindStringSubmatchIndex(block)
	if loc == nil {
		return "", psSpan{}, fmt.Errorf("%s: missing the '- **Severity:**' line", d.PolicyID)
	}
	block = block[:loc[3]] + ins + block[loc[3]:]
	return old[:sp.lo] + block + old[sp.hi:], sp, nil
}

// ---------------------------------------------------------------- README table

var reReadmeRow = regexp.MustCompile("^\\|\\s*`(GO-\\d{3})`\\s*\\|")

// applyReadme is update_readme_md for one policy's row.
func applyReadme(old string, d psDelta) (string, psSpan, error) {
	lines := strings.Split(old, "\n")
	off := 0
	for i, line := range lines {
		m := reReadmeRow.FindStringSubmatch(line)
		if m == nil || m[1] != d.PolicyID {
			off += len(line) + 1
			continue
		}
		cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
		for j := range cells {
			cells[j] = strings.TrimSpace(cells[j])
		}
		var idC, titleC, sevC, scopeC, srcC string
		switch len(cells) {
		case 5:
			idC, titleC, sevC, scopeC, srcC = cells[0], cells[1], cells[2], cells[3], cells[4]
		case 7:
			idC, titleC, sevC, scopeC, srcC = cells[0], cells[1], cells[2], cells[5], cells[6]
		default:
			return "", psSpan{}, fmt.Errorf("%s: the README row has %d cells", d.PolicyID, len(cells))
		}
		row := fmt.Sprintf("| %s | %s | %s | `%s` | %s | %s | %s |", idC, titleC, sevC, d.Severity, fmtVerifiersMD(d.Verifiers), scopeC, srcC)
		lines[i] = row
		return strings.Join(lines, "\n"), psSpan{off, off + len(line)}, nil
	}
	return "", psSpan{}, fmt.Errorf("%s has no row in the README", d.PolicyID)
}

// ---------------------------------------------------------------- the docs pages

// reDocsBlock is the script's update_html_series_file pattern; Go's RE2 has no lazy-DOTALL surprises
// the script does not have, and the optional trailing policy-gov block is captured so it is replaced.
var reDocsBlock = regexp.MustCompile(`(?s)(<h2 id="(go-\d{3})"[^>]*>.*?</h2>\s*<p><strong>Severity:</strong>.*?</p>)(?:\s*<div class="policy-gov"[^>]*>.*?</div>)?`)

// applyDocsPage is update_html_series_file for one policy.
func applyDocsPage(old string, d psDelta) (string, psSpan, error) {
	for _, m := range reDocsBlock.FindAllStringSubmatchIndex(old, -1) {
		if strings.ToUpper(old[m[4]:m[5]]) != d.PolicyID {
			continue
		}
		head := old[m[2]:m[3]]
		vs := d.Severity
		gov := "\n  <div class=\"policy-gov\" data-policy=\"" + d.PolicyID + "\" data-violation-severity=\"" + vs + "\">" +
			`<span class="gov-item"><span class="gov-label">Violation Severity:</span> ` +
			`<span class="sev-pill sev-` + vs + `" data-gov-severity>` + vs + `</span></span>` +
			`<span class="gov-item"><span class="gov-label">Verifikator:</span> ` +
			`<span class="gov-verifiers" data-gov-verifiers>` + fmtVerifiersHTML(d.Verifiers) + `</span></span>` +
			`<span class="gov-actions" data-gov-actions></span></div>`
		return old[:m[0]] + head + gov + old[m[1]:], psSpan{m[0], m[1]}, nil
	}
	return "", psSpan{}, fmt.Errorf("%s has no block in its docs page", d.PolicyID)
}

// applyIkhtisar is update_ikhtisar_html for one policy's row.
func applyIkhtisar(old string, d psDelta, e psEntry) (string, psSpan, error) {
	re := regexp.MustCompile(`(?s)<tr data-policy-row="` + regexp.QuoteMeta(d.PolicyID) + `"[^>]*>.*?</tr>`)
	loc := re.FindStringIndex(old)
	if loc == nil {
		return "", psSpan{}, fmt.Errorf("%s has no row in the docs overview", d.PolicyID)
	}
	sev := pyEscape(e.Severity)
	vsev := pyEscape(d.Severity)
	verHTML := fmtVerifiersHTML(d.Verifiers)
	names := make([]string, 0, len(d.Verifiers))
	for _, v := range d.Verifiers {
		names = append(names, verifierName(v))
	}
	scopeHTML := make([]string, 0, len(e.Scope))
	for _, s := range e.Scope {
		scopeHTML = append(scopeHTML, "<code>"+pyEscape(s)+"</code>")
	}
	tags := pyEscape(strings.TrimSpace(strings.ToLower(d.PolicyID) + " " + strings.ToLower(e.Series) + " " + sev + " " + vsev + " " +
		strings.ToLower(strings.Join(names, " ")) + " " + strings.ToLower(strings.Join(e.Scope, " ")) + " " + strings.ToLower(e.Title)))
	row := `<tr data-policy-row="` + d.PolicyID + `" data-tags="` + tags + `">` +
		`<td><a href="` + path.Base(e.DocsPath) + `#` + e.DocsAnchor + `"><strong><code>` + d.PolicyID + `</code></strong></a></td>` +
		`<td>` + pyEscape(e.Title) + `</td>` +
		`<td><code>` + sev + `</code></td>` +
		`<td data-row-vsev><span class="sev-pill sev-` + vsev + `">` + vsev + `</span></td>` +
		`<td data-row-verifiers>` + verHTML + `</td>` +
		`<td>` + strings.Join(scopeHTML, ", ") + `</td></tr>`
	return old[:loc[0]] + row + old[loc[1]:], psSpan{loc[0], loc[1]}, nil
}

// ---------------------------------------------------------------- gates

// onlyWithin reports whether next differs from old only inside span (of old): same prefix, same
// suffix. It is the "touches only that policy's lines" half of the parity gate.
func onlyWithin(old, next string, sp psSpan) bool {
	if sp.lo < 0 || sp.hi > len(old) || sp.lo > sp.hi {
		return false
	}
	tail := len(old) - sp.hi
	if len(next) < sp.lo+tail {
		return false
	}
	return next[:sp.lo] == old[:sp.lo] && next[len(next)-tail:] == old[sp.hi:]
}

var (
	reGovVSev    = regexp.MustCompile(`<div class="policy-gov"[^>]*data-policy="(GO-\d{3})"[^>]*data-violation-severity="([a-z]+)"`)
	reMDVSevRead = regexp.MustCompile("(?m)^- \\*\\*Violation Severity:\\*\\*\\s*`([a-z]+)`")
)

// psChange is one file's old and new text with the span the change may touch ("" span for a file
// that is re-encoded whole and gated by its own round trip).
type psChange struct {
	Path     string
	Old, New string
	Span     *psSpan
}

// psPlan is what one repository needs: the files it changes, already gated.
type psPlan struct {
	Changes []psChange
	Entry   psEntry
	Catalog string // the new catalog text, kept so the docs plan can be checked against it
}

// gatePlan is the parity gate (design §4.4): every change touches only the policy's own lines, the
// Markdown/HTML severity the plan wrote agrees with the delta, and the catalog agrees with them.
func gatePlan(p psPlan, d psDelta) error {
	for _, c := range p.Changes {
		if c.Span != nil && !onlyWithin(c.Old, c.New, *c.Span) {
			return fmt.Errorf("the change to %s reaches outside %s's own lines", c.Path, d.PolicyID)
		}
		if !utf8.ValidString(c.New) {
			return fmt.Errorf("%s would not be valid UTF-8", c.Path)
		}
		if strings.HasSuffix(c.Path, ".md") && strings.Contains(c.Path, "policies/") && !strings.HasSuffix(c.Path, "README.md") {
			sp, ok := mdSection(c.New, d.PolicyID)
			if !ok {
				return fmt.Errorf("%s lost %s's section", c.Path, d.PolicyID)
			}
			m := reMDVSevRead.FindStringSubmatch(c.New[sp.lo:])
			if m == nil || m[1] != d.Severity {
				return fmt.Errorf("%s: the Markdown severity does not match the catalog", d.PolicyID)
			}
		}
		if strings.HasSuffix(c.Path, ".html") && strings.Contains(c.Path, "kebijakan-golang/") && !strings.HasSuffix(c.Path, "ikhtisar.html") {
			ok := false
			for _, m := range reGovVSev.FindAllStringSubmatch(c.New, -1) {
				if m[1] == d.PolicyID && m[2] == d.Severity {
					ok = true
				}
			}
			if !ok {
				return fmt.Errorf("%s: the page severity does not match the catalog", d.PolicyID)
			}
		}
	}
	return nil
}

// planPolicyRepo computes the golang-coding-policy changes for a delta from the files it reads.
func planPolicyRepo(read func(path string) (string, bool, error), d psDelta) (psPlan, error) {
	idx, ok, err := read("policies/index.json")
	if err != nil {
		return psPlan{}, err
	}
	if !ok {
		return psPlan{}, errors.New("policies/index.json is missing")
	}
	newIdx, e, err := applyCatalog([]byte(idx), d)
	if err != nil {
		return psPlan{}, err
	}
	plan := psPlan{Entry: e, Catalog: newIdx}
	if newIdx != idx {
		plan.Changes = append(plan.Changes, psChange{Path: "policies/index.json", Old: idx, New: newIdx})
	}
	mdPath := path.Clean(e.SourceFile)
	if !strings.HasPrefix(mdPath, "policies/") || strings.Contains(mdPath, "..") {
		return psPlan{}, errors.New("the catalog's source_file points outside policies/")
	}
	md, ok, err := read(mdPath)
	if err != nil {
		return psPlan{}, err
	}
	if !ok {
		return psPlan{}, fmt.Errorf("%s is missing", mdPath)
	}
	newMD, sp, err := applyMarkdown(md, d)
	if err != nil {
		return psPlan{}, err
	}
	if newMD != md {
		plan.Changes = append(plan.Changes, psChange{Path: mdPath, Old: md, New: newMD, Span: &sp})
	}
	rd, ok, err := read("policies/README.md")
	if err != nil {
		return psPlan{}, err
	}
	if !ok {
		return psPlan{}, errors.New("policies/README.md is missing")
	}
	newRD, rsp, err := applyReadme(rd, d)
	if err != nil {
		return psPlan{}, err
	}
	if newRD != rd {
		plan.Changes = append(plan.Changes, psChange{Path: "policies/README.md", Old: rd, New: newRD, Span: &rsp})
	}
	return plan, gatePlan(plan, d)
}

const (
	docsCatalogPath  = "docs/_kebijakan-golang/policies.json"
	docsIkhtisarPath = "docs/kebijakan-golang/ikhtisar.html"
)

// planDocsRepo computes the documentation repository's changes: the bundled catalog (the same transformation
// the policy repository's index gets), the policy's page block and its overview row.
func planDocsRepo(read func(path string) (string, bool, error), d psDelta) (psPlan, error) {
	cat, ok, err := read(docsCatalogPath)
	if err != nil {
		return psPlan{}, err
	}
	if !ok {
		return psPlan{}, errors.New(docsCatalogPath + " is missing")
	}
	newCat, e, err := applyCatalog([]byte(cat), d)
	if err != nil {
		return psPlan{}, err
	}
	plan := psPlan{Entry: e, Catalog: newCat}
	if newCat != cat {
		plan.Changes = append(plan.Changes, psChange{Path: docsCatalogPath, Old: cat, New: newCat})
	}
	page := path.Clean("docs/" + e.DocsPath)
	if !strings.HasPrefix(page, "docs/kebijakan-golang/") || strings.Contains(page, "..") {
		return psPlan{}, errors.New("the catalog's docs_path points outside docs/kebijakan-golang/")
	}
	html, ok, err := read(page)
	if err != nil {
		return psPlan{}, err
	}
	if !ok {
		return psPlan{}, fmt.Errorf("%s is missing", page)
	}
	newHTML, sp, err := applyDocsPage(html, d)
	if err != nil {
		return psPlan{}, err
	}
	if newHTML != html {
		plan.Changes = append(plan.Changes, psChange{Path: page, Old: html, New: newHTML, Span: &sp})
	}
	ik, ok, err := read(docsIkhtisarPath)
	if err != nil {
		return psPlan{}, err
	}
	if !ok {
		return psPlan{}, errors.New(docsIkhtisarPath + " is missing")
	}
	newIK, isp, err := applyIkhtisar(ik, d, e)
	if err != nil {
		return psPlan{}, err
	}
	if newIK != ik {
		plan.Changes = append(plan.Changes, psChange{Path: docsIkhtisarPath, Old: ik, New: newIK, Span: &isp})
	}
	return plan, gatePlan(plan, d)
}
