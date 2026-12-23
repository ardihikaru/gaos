package main

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const repositoryTaskPrefix = "repository-task/"
const repositoryTaskLimit = 5

var repositoryRequestID = regexp.MustCompile(`^[A-Za-z0-9_-]{16,100}$`)
var repositoryBatchID = regexp.MustCompile(`^[0-9a-f]{32}$`)
var repositoryBranch = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]{0,199}$`)
var repositoryCommit = regexp.MustCompile(`^[0-9a-f]{40}$`)

type repositoryTaskInput struct {
	Title       string                 `json:"title"`
	Description string                 `json:"description"`
	Targets     []repositoryTaskTarget `json:"targets"`
}

type repositoryTaskTarget struct {
	Repository string `json:"repo"`
	Branch     string `json:"branch"`
}

type repositoryTaskEntry struct {
	repositoryTaskTarget
	Card    string        `json:"card"`
	Commit  string        `json:"commit"`
	State   string        `json:"state"`
	Issue   int           `json:"issue,omitempty"`
	Attempt string        `json:"attempt,omitempty"`
	Writer  string        `json:"writer,omitempty"`
	LastTry int64         `json:"last_try,omitempty"`
	PR      *repositoryPR `json:"pr,omitempty"` // D-155; nil until somebody opens a pull request
}

type repositoryTaskBatch struct {
	ID          string                `json:"id"`
	Product     string                `json:"product"`
	Actor       string                `json:"actor"`
	Digest      string                `json:"digest"`
	Title       string                `json:"title"`
	Description string                `json:"description"`
	Created     int64                 `json:"created"`
	Entries     []repositoryTaskEntry `json:"entries"`
}

func (b repositoryTaskBatch) clone() repositoryTaskBatch {
	b.Entries = append([]repositoryTaskEntry(nil), b.Entries...)
	return b
}

func (e repositoryTaskEntry) IssueURL() string {
	if e.Issue < 1 {
		return ""
	}
	return "https://github.com/" + e.Repository + "/issues/" + itoa(e.Issue)
}

func (e repositoryTaskEntry) IssueStatus() string {
	switch e.State {
	case "published":
		return "Issue #" + itoa(e.Issue)
	case "rejected":
		return "GitHub refused the issue"
	case "claimed", "uncertain":
		return "Check GitHub before retrying"
	default:
		return "Waiting to publish"
	}
}

func repositoryTaskKey(batch, repo string) string {
	return repositoryTaskPrefix + batch + "/" + repo
}

func repositoryTaskParts(key string) (batch, repo string, ok bool) {
	suffix, found := strings.CutPrefix(key, repositoryTaskPrefix)
	batch, repo, split := strings.Cut(suffix, "/")
	ref, valid := parseRepo(repo)
	return batch, repo, found && split && repositoryBatchID.MatchString(batch) && valid && ref.Forge == forgeGitHub
}

func validRepositoryBranch(branch string) bool {
	if !repositoryBranch.MatchString(branch) || strings.Contains(branch, "..") ||
		strings.HasSuffix(branch, ".") {
		return false
	}
	for _, part := range strings.Split(branch, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

func validRepositoryTaskText(s string, multiline bool) bool {
	if !utf8.ValidString(s) || stripBidi(s) != s {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) && (!multiline || (r != '\n' && r != '\r' && r != '\t')) {
			return false
		}
	}
	return true
}

func normalizeRepositoryTask(in repositoryTaskInput) (repositoryTaskInput, string, error) {
	in.Title = strings.TrimSpace(in.Title)
	in.Description = strings.TrimSpace(in.Description)
	if in.Title == "" || utf8.RuneCountInString(in.Title) > 200 || !validRepositoryTaskText(in.Title, false) {
		return in, "", reject("Enter a valid title with up to 200 characters.")
	}
	if len(in.Description) > 8192 || !validRepositoryTaskText(in.Description, true) {
		return in, "", reject("Enter a valid description with up to 8 KiB.")
	}
	if len(in.Targets) == 0 || len(in.Targets) > repositoryTaskLimit {
		return in, "", reject("Select between one and five repositories.")
	}
	in.Targets = append([]repositoryTaskTarget(nil), in.Targets...)
	seen := make(map[string]bool, len(in.Targets))
	for i := range in.Targets {
		t := &in.Targets[i]
		t.Repository = strings.ToLower(strings.TrimSpace(t.Repository))
		t.Branch = strings.TrimSpace(t.Branch)
		ref, ok := parseRepo(t.Repository)
		if !ok || ref.Forge != forgeGitHub || seen[t.Repository] {
			return in, "", reject("Select distinct GitHub repositories.")
		}
		if !validRepositoryBranch(t.Branch) {
			return in, "", reject("Enter an explicit valid source branch for every selected repository.")
		}
		seen[t.Repository] = true
	}
	sort.Slice(in.Targets, func(i, j int) bool { return in.Targets[i].Repository < in.Targets[j].Repository })
	data, _ := json.Marshal(in) // The input contains only strings and a slice.
	return in, shortHash(string(data), 64), nil
}

func canonicalRepositoryTarget(master Master, allowed map[string]bool, repo string) string {
	if !allowed[strings.ToLower(repo)] {
		return ""
	}
	i := indexFold(master.Repos, repo)
	if i < 0 {
		return ""
	}
	return strings.TrimSpace(master.Repos[i])
}

func (s *MemStore) repositoryEntryLocked(task TaskRecord) (repositoryTaskBatch, repositoryTaskEntry, bool) {
	batchID, repo, ok := repositoryTaskParts(task.DedupKey)
	if !ok {
		return repositoryTaskBatch{}, repositoryTaskEntry{}, false
	}
	batch, found := s.repositoryBatches[batchID]
	if found && batch.Product == task.DeskID {
		for _, entry := range batch.Entries {
			if entry.Card == task.ID && entry.Repository == repo {
				return batch, entry, true
			}
		}
	}
	return repositoryTaskBatch{}, repositoryTaskEntry{}, false
}

func repositoryIssueEvent(batch repositoryTaskBatch, update repositoryTaskEntry, seq, clock int, at int64) Event {
	return Event{Seq: seq, Type: RepositoryIssueState, DeskID: batch.Product,
		Text: "Repository issue: " + update.State, Kind: KindInfo, T: clock, At: at,
		Payload: EventPayload{Task: update.Card, Rule: update.State, Version: update.Issue, Actor: actorAlias(batch.Actor)}}
}
