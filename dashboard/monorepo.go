package main

// The monorepo (D-116, design docs/designs/gitlab-forge.md §4.6): a repository
// may be both a fix target and an automation repository when the product names
// the directory that holds the automation suite (AutoFix.AutomationDirs). Fixes
// never write into that directory; a merge request whose every changed path,
// old and new, lies inside it and is no CI file is a QA merge request, decided
// at open and again at merge.

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// automationDirSegRe is one segment of an automation directory.
var automationDirSegRe = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// automationDirOK reports whether d is 1 to 4 segments of [a-z0-9_-]{1,32}.
func automationDirOK(d string) bool {
	segs := strings.Split(d, "/")
	if len(segs) < 1 || len(segs) > 4 {
		return false
	}
	for _, s := range segs {
		if !automationDirSegRe.MatchString(s) {
			return false
		}
	}
	return true
}

// automationDir is the automation directory of repo, "" when it has none.
func automationDir(af AutoFix, repo string) string {
	return af.AutomationDirs[strings.ToLower(repo)]
}

// automationOnly reports whether repo is an automation repository without a
// directory: the whole repository is automation, as before D-116.
func automationOnly(af AutoFix, repo string) bool {
	return containsFold(af.AutomationRepos, repo) && automationDir(af, repo) == ""
}

// automationRepo reports whether the whole of entry is automation: the auto-fix form
// lists it, or its kind is automation (D-166). An automation directory means the
// repository also holds application code, so the kind is then ignored.
func automationRepo(m Master, entry string) bool {
	return automationDir(m.AutoFix, entry) == "" &&
		(m.RepoKinds[strings.ToLower(entry)] == RepoKindAuto || automationOnly(m.AutoFix, entry))
}

// isAutomationKind reports whether entry is of kind automation (D-170): the stored kind says so,
// or none is stored and the auto-fix form lists the whole repository as automation.
func isAutomationKind(m Master, entry string) bool {
	if automationDir(m.AutoFix, entry) != "" {
		return false
	}
	switch m.RepoKinds[strings.ToLower(entry)] {
	case RepoKindAuto:
		return true
	case "":
		return automationOnly(m.AutoFix, entry)
	}
	return false
}

const (
	whyNoAutomationRepo = `no repository of kind "Automation only": set the kind on the product page`
	whyTwoAutomation    = `more than one repository of kind "Automation only": name one in the auto-fix form`
)

// automationRepos are the product's automation repositories: the ones the auto-fix form lists, or,
// when it lists none, the linked repositories whose kind is automation (D-170).
func automationRepos(m Master) []string {
	if len(m.AutoFix.AutomationRepos) > 0 {
		return m.AutoFix.AutomationRepos
	}
	var out []string
	for _, r := range m.Repos {
		if r = strings.TrimSpace(r); isAutomationKind(m, r) {
			out = append(out, r)
		}
	}
	return out
}

// automationTarget is the one repository the automation script builder and the catalog write may use
// (D-170), or "" and why there is none.
func automationTarget(m Master) (repo, why string) {
	rs := automationRepos(m)
	switch {
	case len(rs) == 0:
		return "", whyNoAutomationRepo
	case len(m.AutoFix.AutomationRepos) == 0 && len(rs) > 1:
		return "", whyTwoAutomation
	case automationDir(m.AutoFix, rs[0]) == "" && !isAutomationKind(m, rs[0]):
		return "", rs[0] + ` is not of kind "Automation only"; set the kind on the product page`
	}
	return rs[0], ""
}

// forRepo is the auto-fix settings as a write to repo sees them: the
// repository's automation directory joins the forbidden globs (D-116).
func (a AutoFix) forRepo(repo string) AutoFix {
	d := automationDir(a, repo)
	if d == "" {
		return a
	}
	c := a.Clone()
	c.ForbiddenGlobs = append(c.ForbiddenGlobs, d+"/**")
	return c
}

// parseAutomationDirs reads the form's automationDirs lines: "<repository> <directory>".
func parseAutomationDirs(lines []string) (map[string]string, error) {
	if len(lines) == 0 {
		return nil, nil
	}
	out := map[string]string{}
	for _, l := range lines {
		parts := strings.Split(l, " ")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return nil, reject("Each automation directory line is '<repository> <directory>'.")
		}
		out[strings.ToLower(parts[0])] = parts[1]
	}
	return out, nil
}

// validateAutomationDirs is D-116's validation of AutoFix.AutomationDirs.
func validateAutomationDirs(a AutoFix) error {
	if len(a.AutomationDirs) > 4 {
		return reject("At most 4 automation directories.")
	}
	for repo, d := range a.AutomationDirs {
		if !automationDirOK(d) || !containsFold(a.AutomationRepos, repo) {
			return reject(fmt.Sprintf("The automation directory of %s is invalid.", repo))
		}
		probe := d + "/x/probe.go"
		for _, g := range a.AllowedGlobs {
			if matchGlob(g, probe) || matchGlob(g, d+"/probe.go") || globCovers(g, d) {
				return reject(fmt.Sprintf("An allowed glob reaches into the automation directory %s/ of %s.", d, repo))
			}
		}
	}
	return nil
}

// globCovers reports whether glob g can match some path under dir/. It is
// conservative: a glob whose literal prefix is a prefix of dir (or the reverse)
// and that contains a wildcard, or that starts with dir/, may reach into it.
func globCovers(g, dir string) bool {
	if strings.HasPrefix(g, dir+"/") {
		return true
	}
	lit := g
	if i := strings.IndexAny(g, "*?["); i >= 0 {
		lit = g[:i]
	} else {
		return false
	}
	return strings.HasPrefix(dir+"/", lit) || lit == ""
}

// qaCIStaticGlobs are the CI configuration paths a QA merge request may not
// touch on either forge. On GitLab the resolved include set (glCIFileSet,
// D-115) is added through qaCIFileSet.
var qaCIStaticGlobs = []string{".github/**", ".gitlab-ci.yml", "**/.gitlab-ci.yml", ".gitlab/**"}

// qaCIFileSet resolves the CI files of a repository at its default branch
// (glCIFileSet on GitLab, set by main.go). nil = the static globs only.
var qaCIFileSet func(ctx context.Context, repo string) map[string]bool

// qaMR reports whether a merge request is a QA merge request (D-116, BR-72):
// every Filename and every non-empty PreviousFilename is under dir/, and none
// of them is a CI file. An empty dir or an empty file list is never QA.
func qaMR(files []ghFile, dir string, ciSet map[string]bool) bool {
	if dir == "" || len(files) == 0 {
		return false
	}
	in := func(p string) bool {
		if p == "" {
			return true
		}
		if !strings.HasPrefix(p, dir+"/") || ciSet[p] || matchAny(qaCIStaticGlobs, p) {
			return false
		}
		return true
	}
	for _, f := range files {
		if f.Filename == "" || !in(f.Filename) || !in(f.PreviousFilename) {
			return false
		}
	}
	return true
}

// qaKind is the classification carried on PREvent.QA.
type qaKind int

const (
	QAUnknown qaKind = iota // no directory, or not computed
	QAYes
	QANo
)

// skip reason of a review planned at merge (D-116): comments only.
const reasonMergedReview = "merged-review"

// automationDirPairs lists the directories as sorted "repo:dir" pairs, for the
// AutoFixConfigured reason (dirs=).
func automationDirPairs(a AutoFix) []string {
	var out []string
	for r, d := range a.AutomationDirs {
		out = append(out, r+":"+d)
	}
	sort.Strings(out)
	return out
}

// qaCISet is the resolved CI file set of repo, nil when no resolver is set or
// the set cannot be read (the static globs still apply).
func qaCISet(ctx context.Context, repo string) map[string]bool {
	if qaCIFileSet == nil {
		return nil
	}
	return qaCIFileSet(ctx, repo)
}

// classifyQA sets ev.QA for a repository with an automation directory (D-116,
// design §4.6) and answers stop=true when the event must plan nothing. On open
// a transient read retries; on merge too. A list that is too large, or another
// refusal, is not QA: the merge request is planned as an ordinary one.
func (f *prFlow) classifyQA(ctx context.Context, m Master, ev *PREvent) (flowOutcome, bool) {
	entry := ev.Org + "/" + ev.Repo
	dir := automationDir(m.AutoFix, entry)
	if dir == "" || (ev.Type != prTypeOpened && ev.Type != prTypeMerged) || ev.Draft || !forgeHas(f.gh, entry) {
		return flowDone, false
	}
	files, err := f.gh.pullFiles(ctx, ev.Org, ev.Repo, ev.PRNumber)
	switch {
	case err != nil && lookupTransient(err):
		f.logf("prflow: qa-classify read %s; retrying", ghErrorClass(err))
		return flowRetry, true
	case err != nil:
		ev.QA = QANo
	case qaMR(files, dir, qaCISet(ctx, entry)):
		ev.QA = QAYes
		f.logf("prflow: skip qa-mr")
		return flowDone, true
	default:
		ev.QA = QANo
	}
	return flowDone, false
}
