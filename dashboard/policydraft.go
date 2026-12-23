package main

import (
	"path"
	"regexp"
	"strconv"
	"strings"
)

// The Markdown of a proposed policy, in the exact format of the policy repositories (docs/designs/policy-numbers.md
// §3.6), for a person to finish and paste. Its texts come from a model that read an untrusted pull request.

// mdBlockRe is a line start Markdown could read as a block of its own.
var mdBlockRe = regexp.MustCompile("^([-#+*=_~|`]|[0-9]{1,9}[.)])")

// mdProse makes a text safe to paste into a published Markdown page: no HTML of its own.
func mdProse(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// mdLine is one line of prose. A code span keeps its characters, because Markdown shows an escape inside one.
// Anything that makes it unclear where a span starts escapes the whole line.
func mdLine(s string) string {
	parts := strings.Split(s, "`")
	if len(parts)%2 == 0 || strings.Contains(s, "``") || strings.Contains(s, `\`) {
		return mdProse(s)
	}
	for i := 0; i < len(parts); i += 2 {
		parts[i] = mdProse(parts[i])
	}
	return strings.Join(parts, "`")
}

// mdParagraph is a line that stands on its own: it cannot start a heading, a list or a fence.
func mdParagraph(s string) string {
	out := mdLine(s)
	if loc := mdBlockRe.FindStringIndex(s); loc != nil && !(s[0] == '`' && !strings.HasPrefix(s, "``")) {
		out = out[:loc[1]-1] + `\` + out[loc[1]-1:]
	}
	return out
}

// mdFenced is a code block whose fence is longer than any inside it.
func mdFenced(lang, code string) string {
	ticks := fence
	for strings.Contains(code, ticks) {
		ticks += "`"
	}
	return ticks + lang + "\n" + code + "\n" + ticks
}

// draftLanguage is the language of the file the problem was found in, and how it starts a comment.
func draftLanguage(p PolicyProposal) (lang, comment string) {
	file := ""
	if len(p.Occurrences) > 0 {
		file = p.Occurrences[0].Path
	}
	switch ext := strings.ToLower(path.Ext(file)); {
	case ext == ".go", file == "" && p.Kind == policyKindBE:
		return "go", "//"
	case ext == ".tsx":
		return "tsx", "//"
	case ext == ".ts", file == "":
		return "ts", "//"
	case ext == ".sql":
		return "sql", "--"
	case ext == ".graphql", ext == ".graphqls":
		return "graphql", "#"
	}
	return "text", "#"
}

// draftCode keeps the lines of an example from being read as a policy: the repositories' own tools look for
// headings, anchors and fields inside code blocks too.
func draftCode(code string) string {
	lines := strings.Split(code, "\n")
	for i, l := range lines {
		for _, bad := range []string{"#", "<a id", "---", "- **"} {
			if strings.HasPrefix(l, bad) {
				lines[i] = " " + l
				break
			}
		}
	}
	return strings.Join(lines, "\n")
}

func draftScope(p PolicyProposal, x *policyIndex) string {
	repo := ""
	if len(p.Occurrences) > 0 {
		_, repo, _ = strings.Cut(p.Occurrences[0].Repo, "/")
	}
	var each []string
	for _, one := range splitScope(p.Scope) {
		one = strings.TrimLeft(strings.TrimPrefix(one, "./"), "/")
		if repo != "" && !startsWithRepo(one, p, x) {
			one = repo + "/" + one
		}
		each = append(each, "`"+one+"`")
	}
	if len(each) == 0 {
		return "TODO: the paths it applies to"
	}
	return strings.Join(each, ", ")
}

// proposalDraft is the policy's block. id is its number, or "" while it has none; x may be nil.
func proposalDraft(p PolicyProposal, id string, x *policyIndex) string {
	p.Title, p.Rule = strings.Join(strings.Fields(p.Title), " "), strings.Join(strings.Fields(p.Rule), " ")
	if id == "" {
		id = policyIDPrefix(p.Kind) + "-___"
	}
	anchor := strings.ToLower(id)
	severity := "should-fix"
	if p.Severity == "high" || p.Severity == "critical" {
		severity = "blocker"
	}
	var b strings.Builder
	w := func(s ...string) { b.WriteString(strings.Join(s, "") + "\n") }
	w("---\n")
	if p.Kind != policyKindBE {
		w(`<a id="`, anchor, `"></a>`)
	}
	w("## ", id, " — ", mdLine(p.Title), "\n")
	w("- **Severity:** `", severity, "`")
	w("- **Violation Severity:** `", p.Severity, "`")
	w("- **Verifiers:** _Unverified_")
	w("- **Scope:** ", draftScope(p, x))
	if p.Kind == policyKindBE {
		docs := "TODO: the page and anchor in the documentation"
		if x != nil {
			if s := x.find(policySeriesOf(id)); s != nil && s.DocsPath != "" {
				docs = "`" + s.DocsPath + "#" + anchor + "`"
			}
		}
		w("- **Docs Anchor:** ", docs)
	} else {
		source := "TODO: where this rule comes from"
		if len(p.Occurrences) > 0 && prGitHubURL(p.Occurrences[0].Repo, p.Occurrences[0].Number) != "" {
			source = "`" + p.Occurrences[0].Repo + "#" + strconv.Itoa(p.Occurrences[0].Number) + "` (the pull request it was found on; GAOS proposal " + p.ID + ")"
		}
		w("- **Source:** ", source)
	}
	rule := "TODO: what must and must not be done, and why."
	if strings.TrimSpace(p.Rule) != "" {
		rule = mdParagraph(p.Rule)
	}
	w("\n### Rule\n", rule)
	w("\n### When Violated — Expected Fix\nTODO: what the developer changes.")
	lang, comment := draftLanguage(p)
	good := comment + " TODO: the corrected code"
	if p.Example != "" {
		good = draftCode(p.Example)
	}
	w("\n### Examples\n", mdFenced(lang, comment+" ❌ VIOLATION\n"+comment+" TODO: the code that breaks the rule\n\n"+comment+" ✅ EXPECTED\n"+good))
	w("\n### Detection Cue\nTODO: what a reviewer looks for in the diff.")
	return b.String()
}
