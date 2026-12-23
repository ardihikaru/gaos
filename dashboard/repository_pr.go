package main

import (
	"regexp"
	"strings"
)

// The pull request of a repository card (D-155, BR-81, docs/designs/repository-task-pr.md): the stored
// record, the sentences and the texts sent to GitHub. repository_pr_run.go does the work.

const (
	repoPRWorking = "working"
	repoPRFailed  = "failed"
	repoPROpen    = "open"

	stepCheck    = "check"
	stepCommit   = "commit"
	stepBranch   = "branch"
	stepPull     = "pull"
	stepReviewer = "reviewer"
	// D-156 (docs/designs/merge-ok.md §3.6): label and start follow the pull request too; merge is a click
	// of its own.
	stepLabel = "label"
	stepStart = "start"
	stepMerge = "merge"

	repoPRMaxRounds = 5
	// repoPRStale is when a "working" record means that GAOS stopped in the middle.
	repoPRStale = 120
)

// repositoryPR is the progress of a card's pull request, stored in its batch entry. A stored value is
// never changed in place: clone copies the entries, not what they point to.
type repositoryPR struct {
	State    string             `json:"state"`
	Step     string             `json:"step,omitempty"` // being done, or failed; "" when all is done
	Fail     string             `json:"fail,omitempty"` // a reason code
	Claim    string             `json:"claim"`
	By       string             `json:"by,omitempty"`      // alias of who started it
	Retried  string             `json:"retried,omitempty"` // alias of who clicked last, when another
	At       int64              `json:"at"`
	Attempt  int                `json:"attempt,omitempty"` // 0: not known
	Round    int                `json:"round"`
	Digest   string             `json:"digest,omitempty"`
	Files    []repositoryPRFile `json:"files,omitempty"`
	Branch   string             `json:"branch,omitempty"`
	Commit   string             `json:"commit,omitempty"`
	Link     string             `json:"link,omitempty"` // "" | linked | refused | unknown
	Number   int                `json:"number,omitempty"`
	Author   string             `json:"author,omitempty"`
	Reviewer string             `json:"reviewer,omitempty"`

	// D-156. FailText is a reason in words, for the codes that have no sentence of their own. Review, OK
	// and Merged belong to the commit: a step's write never changes them (writeRepositoryPR).
	FailText string         `json:"failText,omitempty"`
	Review   *repoPRVerdict `json:"review,omitempty"`
	OK       string         `json:"ok,omitempty"`      // the commit that is in Merge OK
	MergeBy  string         `json:"mergeBy,omitempty"` // alias of who clicked Merge last
	MergeAs  string         `json:"mergeAs,omitempty"` // the account GAOS merged with
	Merged   *repoPRMerged  `json:"merged,omitempty"`
}

// repoPRVerdict is what the AI review of a commit came to. Reply tells a new run of the same card from a
// post that is tried again.
type repoPRVerdict struct {
	Card    string `json:"card"`
	Commit  string `json:"commit"`
	Verdict string `json:"verdict"`
	Reply   string `json:"reply,omitempty"`
}

// repoPRMerged is the merge. By is "" when it was done on GitHub.
type repoPRMerged struct {
	At     int64  `json:"at"`
	By     string `json:"by,omitempty"`
	Login  string `json:"login,omitempty"`
	Commit string `json:"commit,omitempty"`
}

// afterPull reports a step that follows the pull request and needs nothing of the card.
func afterPull(step string) bool {
	return step == stepLabel || step == stepReviewer || step == stepStart
}

type repositoryPRFile struct {
	Kind string `json:"kind"`
	Path string `json:"path"`
	Mode bool   `json:"mode,omitempty"` // the file's mode changed, which GitHub's list does not show
}

// busy reports a click whose work is still going on.
func (p *repositoryPR) busy(now int64) bool {
	return p != nil && p.State == repoPRWorking && now-p.At < repoPRStale
}

// reason is the code of what stopped it: an old "working" record was interrupted.
func (p *repositoryPR) reason() string {
	if p.State == repoPRWorking {
		return "interrupted"
	}
	return p.Fail
}

// branchBegun reports that a branch of this round may exist on GitHub.
func (p *repositoryPR) branchBegun() bool {
	return p.Number > 0 || p.Step == stepBranch || p.Step == stepPull || afterPull(p.Step)
}

func (p *repositoryPR) actor() string {
	if p.Retried != "" {
		return p.Retried
	}
	return p.By
}

func repositoryPullURL(repo string, n int) string {
	if n < 1 {
		return ""
	}
	return "https://github.com/" + repo + "/pull/" + itoa(n)
}

// repositoryPREvent writes a change of the record on the timeline with the existing event type: the
// catalog is closed (BR-05). It names who clicked, and what was published.
func repositoryPREvent(batch repositoryTaskBatch, card string, p repositoryPR, seq, clock int, at int64) Event {
	text := "Repository pull request: " + p.State
	if p.Step != "" {
		text += " (" + p.Step + ")"
	}
	if p.Commit != "" {
		text += ", commit " + firstN(p.Commit, 7) + ", files " + firstN(p.Digest, 12)
	}
	rule, actor := "pr-"+p.State, p.actor()
	switch {
	case p.Merged != nil:
		text, rule, actor = "Repository pull request: #"+itoa(p.Number)+" merged on GitHub", RulePRMerged, p.Merged.By
		if actor != "" {
			text = "Repository pull request: #" + itoa(p.Number) + " merged by " + actor
		}
		text += ", commit " + firstN(p.Commit, 7)
	case p.Step == stepMerge:
		actor = p.MergeBy
	}
	return Event{Seq: seq, Type: RepositoryIssueState, DeskID: batch.Product, Text: text, Kind: KindInfo, T: clock, At: at,
		Payload: EventPayload{Task: card, Rule: rule, Version: p.Number, Actor: actor}}
}

// ---------------------------------------------------------------- the sentences

var repoPRStepText = map[string]string{
	stepCheck: "checking the files", stepCommit: "creating the commit", stepBranch: "creating the branch",
	stepPull: "opening the pull request", stepReviewer: "asking for the review",
	stepLabel: "adding the label", stepStart: "starting the AI review", stepMerge: "merging",
}

// repoPRSentence is the reason an operator reads (§3.6).
func repoPRSentence(code, repo, branch, reviewer string) string {
	switch code {
	case "token-refused":
		return "GitHub refused the issue token. It needs Contents: write and Pull requests: write on " + repo + "."
	case "token-invalid":
		return "GitHub did not accept the issue token. It may have expired."
	case "rate-limited":
		return "GitHub asked GAOS to slow down. Try again in a few minutes."
	case "no-answer":
		return "GitHub did not answer in time."
	case "github-error":
		return "GitHub refused this step."
	case "reviewer-refused":
		return "GitHub did not accept " + reviewer + " as a reviewer. They need access to the repository."
	case "files-changed":
		return "The files changed since you looked. Check the list again."
	case "change-refused":
		return "This change or its repository may not be sent from here: see the list, or whether the repository has CI or is no longer private."
	case "worker-unread":
		return "The changed files could not be read from the worker."
	case "tree-differs":
		return "GitHub stored something else than the files GAOS sent. Nothing was published."
	case "branch-taken":
		return "The branch " + branch + " already exists with other work in it. Rename or delete it on GitHub, then try again."
	case "too-many-rounds":
		return "Too many branches for this card."
	case "not-allowed-now":
		return "The card moved, ran again, or its repository is no longer enabled."
	case "interrupted":
		return "GAOS was interrupted."
	}
	return "The reason is not known."
}

// ---------------------------------------------------------------- the texts for GitHub

// repositoryPRBranch is gaos/issue-<number>-<title>, with -r2 and on for a later round.
func repositoryPRBranch(issue int, title string, round int) string {
	name := issueRefPrefix + itoa(issue)
	if s := strings.Trim(firstN(slug(title), 40), "-"); s != "" {
		name += "-" + s
	}
	if round > 1 {
		name += "-r" + itoa(round)
	}
	return name
}

var (
	titleMention = regexp.MustCompile(`([@#])([\pL\pN])`)
	titleGH      = regexp.MustCompile(`(?i)\b(GH)-(\d)`)
)

// repositoryPRTitle is the card's title made harmless on GitHub: it mentions nobody, refers to no other
// issue and skips no check.
func repositoryPRTitle(title string) string {
	title = titleMention.ReplaceAllString(title, "$1 $2")
	title = titleGH.ReplaceAllString(title, "$1 $2")
	return firstN(strings.NewReplacer("://", ": //", "[", "(", "]", ")").Replace(title), 250)
}

var templatePlaces = []string{".github/pull_request_template.md", "pull_request_template.md", "docs/pull_request_template.md",
	".github/pull_request_template/pull_request_template.md"}

const templateMaxBytes = 32 << 10

// templateNode finds the repository's pull request template in a commit's files.
func templateNode(files map[string]ghTreeNode) (ghTreeNode, bool) {
	for _, place := range templatePlaces {
		for p, n := range files {
			if strings.EqualFold(p, place) && n.Type == "blob" && n.Mode != modeSymlinkGit && n.Size <= templateMaxBytes {
				return n, true
			}
		}
	}
	return ghTreeNode{}, false
}

var mdHeading = regexp.MustCompile(`^ {0,3}#{1,6}\s`)

// repositoryPRBody puts GAOS's text under the template's description heading. Everything else stays as
// it is, and every box unticked: GAOS cannot vouch for one.
func repositoryPRBody(template string, closes bool, issue int, files []repositoryPRFile) string {
	ref := "Refs #"
	if closes {
		ref = "Closes #"
	}
	n := "#" + itoa(issue)
	lines := strings.Split(strings.ReplaceAll(template, "\r\n", "\n"), "\n")
	at, indonesian, fenced := -1, false, false
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			fenced = !fenced
		}
		if low := strings.ToLower(l); !fenced && mdHeading.MatchString(l) && (strings.Contains(low, "deskripsi") || strings.Contains(low, "description")) {
			at, indonesian = i, strings.Contains(low, "deskripsi")
			break
		}
	}
	say := "An AI agent made this change from issue " + n + ". GAOS did not build it or run its tests."
	words := map[string]string{changeNew: "new", changeChanged: "changed", changeDeleted: "deleted"}
	if indonesian {
		say = "Perubahan ini dibuat oleh agen AI dari issue " + n + ". GAOS tidak melakukan build dan tidak menjalankan tesnya."
		words = map[string]string{changeNew: "baru", changeChanged: "diubah", changeDeleted: "dihapus"}
	}
	text := []string{ref + itoa(issue), "", say, ""}
	for _, f := range files {
		text = append(text, "- `"+f.Path+"` ("+words[f.Kind]+")")
	}
	if at < 0 {
		if strings.TrimSpace(template) == "" {
			return strings.Join(text, "\n") + "\n"
		}
		return strings.Join(text, "\n") + "\n\n" + strings.Join(lines, "\n")
	}
	rest := lines[at+1:]
	for i, l := range rest {
		if mdHeading.MatchString(l) {
			break
		}
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "(") && strings.HasSuffix(l, ")") && strings.Count(l, "(") == 1 && strings.Count(l, ")") == 1 {
			rest = append(append([]string(nil), rest[:i]...), rest[i+1:]...)
			break
		}
	}
	out := append(append([]string(nil), lines[:at+1]...), "")
	out = append(out, text...)
	if len(rest) > 0 && strings.TrimSpace(rest[0]) != "" {
		out = append(out, "")
	}
	return strings.Join(append(out, rest...), "\n")
}
