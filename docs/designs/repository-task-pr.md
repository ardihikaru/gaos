# A repository card opens its own pull request, on a click

Status: **In Review**, revision 5 (2026-12-23; one account for both roles, asked for by the operator, §3.5), after three rounds (`reviews/repository-task-pr-triage-1.md`, `-triage-2.md`, `-triage-3.md`). Line references: `main` at v0.114.0 (e734bd3).
Security lens: applies (a write token, a new worker route, a new back-office action, agent-written content leaving GAOS).
Numbers claimed: D-154, BR-81, TC-1361 to TC-1370, v0.115.0. They are taken again at the last rebase.

**Terms**

- **Repository card**: a card made by "New repository task". GAOS opens a GitHub issue for it and pins one commit of one branch (`repositoryTaskEntry`: `Branch`, `Commit`, `Issue`; `dashboard/repository_task.go:32`).
- **Checkout**: the card's own copy of the repository on the **worker** (ai-claude-cli), folder `<workspace>/source`. The agent edits it. It stays there after the turn.
- **Pinned commit**: `entry.Commit`, the commit the checkout was made from.
- **Issue token**: the fine-grained GitHub token GAOS opens issues with (`GAOS_GITHUB_ISSUE_TOKEN_FILE`, `dashboard/githubissues.go:24`). It belongs to the account that opens issues, and is not the review token.
- **Timing sheet**: the dialog the `i` button on a card opens (`timing-modal`, `dashboard/templates/needs.html:164`; D-153).
- **Grant**: a value only GAOS can compute, which the worker checks before it lets a job into a checkout (`repositoryGrant`, `dashboard/repository_dispatch.go:47`; `Provisioner.JobPath`, `apps/ai-cli-common/workspace/git_source.go:118` of the workspace repository).
- **ai-manager**: the gateway between GAOS and the workers. **Brain Town**: the service that passes GitHub's webhook events to GAOS. **AI switch**: the operator's off switch for every AI call (D-133).
- **Review** and **Ready**: board columns; a card in Review has the status `REVIEW`. **Attempt**: one run of the AI on a card, numbered from 1.
- **Auto-fix**: another GAOS feature that opens draft pull requests on `gaos/fix-` branches with its own token. It is off by the operator's choice, and this design does not need it.
- **The workspace repository**: `ardi-personal-workspace-ai`, which holds the worker and ai-manager. Paths starting with `apps/` are in it and cannot be checked from here.

## 1. The problem

The agent is told "Keep changes local. Do not push or merge" (`dashboard/runner.go:699`). So when a repository card reaches **Review**, the finished code sits on the worker. The operator cannot see which files changed, and must log in to a server to turn them into a pull request.

The operator decided (2026-12-23):

- The branch is created **from the issue**, so it shows under **Development** on it, and the pull request goes to the card's source branch.
- The issue's account opens the pull request. Another account, set by the operator, is the requested reviewer.
- It happens **only when the operator clicks**.

## 2. What the operator sees

The timing sheet of a repository card gains a section, **Result**, between "AI progress" and the totals. It has content while the card is in Review, and afterwards whenever a pull request was started for the card.

```
RESULT
 + pkg/utils/age/age_test.go                        new
 ~ pkg/utils/age/age.go                             changed
 − pkg/utils/age/old.go                             deleted

 Creates the branch gaos/issue-251-unit-tests-for-getagecategory from issue #251
 and a pull request into develop. Opened by octo-writer, reviewed by octo-reviewer.
                                            [ Open pull request ]
```

The **first** row that fits decides.

| Situation | What the section says | Button |
|---|---|---|
| There is a pull request, merged | "Pull request **#252** was merged." | none |
| There is one, open | "Pull request **#252** is open" as a link, the branch, the author, the reviewer, the sentence about the issue (§3.4). If the card has run again since: "It holds the files of attempt 4. Later changes are not in it." If GitHub cannot be read now: "was opened", without a state. | none; **Ask for the review again** when that step failed or was interrupted, in any column |
| There is one, closed without a merge, and the card has not run again | "Pull request **#252** was closed. Reopen it on GitHub, or run the card again." | none |
| Working, younger than 2 minutes | "Opening the pull request: creating the branch…", updated every 2 s | disabled |
| Failed, or `working` for longer (then the reason is "GAOS was interrupted."), and the card is not in Review | "Stopped while creating the branch. <reason> Move the card back to Review to continue." | none |
| The same in Review, and our commit exists | "Stopped while creating the branch. <reason>" and the list **of that commit** | **Try again** |
| Reading | "Reading the changed files…" The sheet opens at once; this part loads after it. | none |
| The files cannot be read | "The changed files could not be read: <reason>." Reasons: the worker did not answer; the worker does not support this yet; the checkout is gone; the worker refused GAOS's key; the AI switch is off; too many files; it took too long; GitHub's reasons of §3.6. | **Read again** |
| No file differs | "The AI changed no files." | none |
| Something is refused (§3.3) | The list, the reason beside each refused file or above the list, and "This change cannot be sent from here. Make the pull request by hand, or move the card to Ready to run it again." | none |
| Ready | The list, the sentence above, which states what the click does on GitHub, and "GAOS has checked the files for known secrets, but nobody has read them." There is no second confirmation. After a failure without a commit, or a closed pull request with a newer attempt, that line comes first. | **Open pull request** |

Three things change a row without replacing it. Ignored paths: "2 ignored paths are left out:" and the first 5. Not set up: the button is left out and the text is "Opening pull requests is not set up: GAOS_REPOSITORY_PR_REVIEWER is empty." Not an auto-fix admin, or read-only: the button is left out and the text is "Your account cannot open pull requests."

The card gains a link **PR #252** beside "GitHub issue" (`dashboard/templates/repository_task.html:60`, `static/board.js`). The card **stays in Review**.

Markup rules: a change is a word as well as a sign, never colour alone. The button keeps its place and size while disabled. Paths wrap (`overflow-wrap: anywhere`) and are escaped. No animation is added. A new state is read out through the sheet's existing live region `tmSay-KEY`, which is outside the section (`needs.html:176`).

## 3. How it works

### 3.1 No git command uses the checkout's `.git`

The agent can write everywhere in its checkout, **including `.git`**. A `.git/config` can name programs that git then runs: with a planted `core.fsmonitor`, a plain `git status` ran it (tried 2026-12-23, git 2.43, the worker's version).

1. The **worker** lists the checkout's files with an empty Git folder of its own, and answers with each file's path, mode, size and **git blob hash**, `sha1("blob <size>\0<content>")`, which it computes itself.
2. **GAOS** asks GitHub for the file list of the pinned commit, `GET /repos/{o}/{r}/git/trees/{commit}?recursive=1`, which has the same hashes.
3. GAOS compares the two. The base is GitHub's, never the worker's.

What the agent did inside `.git` has no effect on the result.

### 3.2 The worker route

`POST /v1/workspaces/{id}/checkout`, body `{"grant":"…","paths":[…],"content":false}`. It only reads; it is a POST so that the grant is in no URL or access log.

- **Who may call it:** the workspace admin bearer (`requireBearer`), like the other provisioning routes. The grant ties the request to one workspace and commit; it is derived from the same key as the bearer's caller holds, so it is a check against mistakes and mix-ups, not a second secret.
- **No `paths`:** the list, `{"files":[{"path","mode","sha","size"}],"ignored":["…"],"ignoredCount":n}`.
- **With `paths`** (at most 200, none with a `.git` part or below a symlink): the same for those paths, with `"missing":true` for one that is not there. With `content` true (at most 50 paths): the content in base64.
- **How it lists:** `git ls-files -o --exclude-standard -z`, and once more with `-i --directory` for the ignored paths. `--git-dir` is a new, empty, bare folder in a private temporary directory, `--work-tree` the checkout, and the environment is `gitRun`'s (`git_source.go:92`: no global or system config), with `HOME` and `XDG_CONFIG_HOME` also set to the private folder, because git otherwise reads an ignore file from there. Git then reads the checkout's `.gitignore` files, which are patterns, and no config from it. It does not descend into ignored folders, so a `node_modules` costs nothing. Tried on a checkout with a hostile fsmonitor, filter, hook and exclude file: nothing ran, nothing was hidden.
- **How it reads:** through `os.Root` opened on the checkout folder, so no path or symlink leads outside. A symlink is not followed: mode `120000`, hash of its target text. A folder with its own `.git`, a file with more than one hard link, and anything that is not a regular file get mode `other` and no hash.
- **Limits:** 20,000 listed files, 512 MiB hashed, 256 KiB for one content and 1 MiB for all, 20 s for the request. Git runs under the request's context and is killed with it. One listing at a time per worker; a second waits inside its 20 s. The provisioner's lock is held only for looking up the source and checking the grant.
- **Errors** have a `code` in the body: `no-checkout` (409), `bad-grant` (403), `too-large` (413), `timeout` (504). A 404 without a code therefore means that the worker or ai-manager is older than this route.

The checkout stays until somebody deletes the workspace. GAOS does not. A repository job runs in a container that sees only its own workspace folder and has no network but the AI provider (`apps/ai-claude-cli/internal/claudeexec/repository.go`), so another repository card cannot change it. An ordinary job of the same worker is not in such a container (L6).

ai-manager passes `POST /admin/workspaces/{id}/checkout?provider=<vendor>` to the **one** worker of that provider, with the handler that already does so for `/files` (`WorkspaceFiles`, strict admin bearer). Repository cards run only on `claude` and its named accounts (`dashboard/repository_dispatch.go:21`), and each of these is one worker. `provider=antigravity`, which is a pool, is refused with 400.

### 3.3 What GAOS accepts

`prepareRepositoryChange` builds the change. The section and the click both use it.

1. Compute the workspace id, vendor and grant with the function the dispatch uses (`dashboard/runner.go:687-693`, moved into one function), except that the vendor comes from the card's latest run record. A changed setting then does not look on the wrong worker.
2. Read the worker's list and GitHub's tree. The tree read has its own limit of 16 MiB, since the client's normal 4 MiB cuts an answer without an error (`dashboard/github.go:322`, `:387`). A tree over the limit, over 20,000 entries or marked `truncated` is "too many files".
3. Ask the worker about the paths that are in the tree and not in the list. One that exists is tracked although an ignore rule names it, and is compared like the others. One that is missing is **deleted**. More than 200 such paths is "too many files".
4. In both with another hash or mode is **changed**, only on the worker is **new**. A submodule entry (`160000`) counts as unchanged when its folder is missing or empty; otherwise it is refused.
5. Read the content of new and changed files and check the hash. A mismatch means the file moved between two reads: "The files changed while they were read. Read them again."
6. For changed files, read the pinned version from GitHub by its hash (`GET git/blobs/{sha}`, a new method), 5 at a time. One over 1 MiB, which the tree already says, is "too large to check".

Every read uses the issue token's client (`repositoryIssueWriter.github`), so a missing repository permission shows before the click.

Refused, each with its own sentence. **Every rule about a path also applies to a deleted file:**

| Rule | Why |
|---|---|
| More than 50 changed files, a file over 256 KiB, over 1 MiB in total | Too large for a change nobody has read, and the worker's limit |
| A path that `fixPathOK` refuses (`dashboard/autofixcheck.go:80`) | It ends up in a commit and a description |
| A new or changed file whose mode is not `100644` or `100755` | No symlinks, submodules, hard links or special files |
| CI and ownership, in any folder and letter case: `.github/**`, `CODEOWNERS`, `.gitlab-ci.yml`, `.gitlab/**`, `Jenkinsfile*`, `.circleci/**`, `azure-pipelines*.yml`, `bitbucket-pipelines.yml`, `.drone.yml`, `.travis.yml`, `.buildkite/**`, `.woodpecker*`, `appveyor.yml`, `cloudbuild.y*ml` | They decide what runs with secrets and who must review |
| Instructions for AI tools, in any folder and letter case: `CLAUDE.md`, `CLAUDE.local.md`, `AGENTS.md`, `GEMINI.md`, `.claude/**`, `.mcp.json`, `.cursor/**`, `.cursorrules`, `.windsurfrules`, `.gemini/**`, `.codex/**`, `.agents/**`, `.clinerules`, `.roo/**` | They steer the next agent |
| Files that run or hide things on a developer's machine or in a review, in any folder and letter case: `.gitattributes`, `.vscode/**`, `.devcontainer/**`, `.husky/**`, `.githooks/**`, `.idea/**`, `.envrc`, `.pre-commit-config.yaml`, `.gitmodules` | A `.gitattributes` line can make GitHub hide a file's changes from the reviewer |
| A path whose lower-case form makes `isEnvFile` true (`dashboard/egress.go:399`), or that holds a known secret shape | Its name says it holds secrets, or is one. The sentence does not repeat the path in the second case |
| A file that is not UTF-8 text | It cannot be checked |
| An added line that looks like a secret (below), for which `hasBidi` is true (`dashboard/prbody.go:78`), or with another invisible character (U+2061 to U+2064, U+E0000 to U+E007F) | A credential, or text that reads differently from what it does. The sentence gives the file and the line number, never the text |
| **The repository has a CI file** (below) | CI would run the code before anyone has read it |
| A repository that is not private (`repoPrivate`, `dashboard/githubwrite.go:437`) | What is published there cannot be taken back |

"Added line" is `changedLines(fixLines(old), fixLines(new))` (`dashboard/autofixcheck.go:185`, `:229`), as in the auto-fix.

**What looks like a secret.** `screenBody` (`dashboard/prreview.go:447`) was made for prose and packets. Its assignment rule fires on code such as `token = getToken()`, and one hit would refuse a whole change. So a line is refused when one of these holds:

- a detector of the shared table other than `env-assignment` matches: private keys, JWTs and the known token shapes. The table gains GitHub's fine-grained shape `github_pat_…`, which it lacks (`dashboard/egress.go:376`);
- a name with secret, token, api key, private key or access key in it is given a **quoted** text of 12 or more characters without a space, or a name with password or passwd in it a quoted text of 8 or more characters;
- an XML element with such a name holds 6 or more characters;
- the file is a configuration or shell file (`.yml`, `.yaml`, `.properties`, `.ini`, `.toml`, `.conf`, `.cfg`, `.sh`, `.tf`, `.tfvars`, `.gradle`, or no extension) and `screenBody` matches.

Measured on 2026-12-23 over whole files, not only added lines, in five repositories of the operator (346 to 13,537 files each): `screenBody` alone would flag 20, 26, 170, 154 and 13 files; this rule flags 10, 6, 92, 11 and 10. What it misses, on purpose: a quoted password under 8 characters, and an unquoted one outside the listed file types.

**CI.** The branch is in the same repository, so its workflows run the agent's tests and build scripts, with the repository's secrets, a write token, a cloud identity or the company network, depending on what the workflow says. The auto-fix reads the workflows to judge this (`ciSecretsRisk`, `dashboard/autofixcheck.go:717`), together with a written consent and drafts. Its reading knows three events and not all filters, write tokens or own runners, so it cannot carry this alone. This design does not judge:

- GAOS resolves the source branch and the default branch to commits, and reads the file list of both and of the pinned commit. A CI file in **any** of the three refuses the change: a `.yml` or `.yaml` file under `.github/workflows/` or `.github/actions/`, or one of the other CI files in the table above. The sentence names it: "This repository has CI (ci.yml), which could run this code before anyone has read it. Make the pull request by hand."
- A branch that cannot be resolved, or a list that cannot be read in full, refuses too. "None" is only concluded from a complete list.
- There is **no setting to allow it**. Allowing it safely needs the diff before the click and a consent tied to the CI files as they are; that is a design of its own.
- **This and "private" are checked again directly before the branch and before the pull request, on every try.**

The first repository has no CI file (checked at the pinned commit, 2026-12-23). Three of the four others looked at have a GitHub workflow, so the button will not work there yet. This is OQ-40 for one more kind of branch, and the register says so.

**One refused file refuses the whole change.** Sending the rest would make a pull request nobody wrote.

The result has a **digest**: SHA-256 over the pinned commit and each change's sign, path, mode and hash, in path order.

**Cost.** The section's GET has 25 s. One preparation runs at a time per card and two in the whole dashboard; another request for the same card waits for the same result. A result is kept in memory for 60 s per card and attempt. A result that could not be read is kept for 10 s. A click never uses a kept result, and goes before waiting reads.

### 3.4 The click

`POST /products/{id}/board/cards/{taskId}/pull-request`, form field `seen` (the digest the operator was shown). It stores the claim, starts the work in the background with a deadline of 90 s, and answers at once with the section in the state `working`, which then polls. Closing the browser changes nothing.

The batch record (`RepositoryTaskBatch.receipt`, a JSON string) keeps the progress in a new optional field of the entry. The schema does not change, and older records read as "no pull request".

```go
type repositoryPR struct {
	State    string // "working" | "failed" | "open"
	Step     string // the step being done, or the one that failed: "check" | "commit" | "branch" | "pull" | "reviewer" | "" when all is done
	Fail     string // a reason code of §3.6, "" unless something failed
	Claim    string // random, new for each click
	By, Retried string // aliases (actorAlias): who started it; who clicked last, when that is somebody else
	At       int64  // when Step was stored
	Attempt  int    // the card's attempt the files came from; 0 when it is not known
	Round    int    // 1, and one more for each rework after a branch was made
	Digest   string
	Files    []repositoryPRFile // sign and path of each change, at most 50
	Branch   string
	Commit   string // GitHub's id of our commit
	Link     string // "" | "linked" | "refused" | "unknown"
	Number   int
	Author   string // the issue token's login at the claim (selfLogin)
	Reviewer string
}
```

The author is read from the token at each claim and not taken from the entry's `Writer`, since the token file may belong to somebody else by then. The entry holds a pointer to this value; a saved value is never changed in place, each step stores a new one, because `clone` copies the entries and not what they point to.

The record is changed by two operations, both under the store's lock, modelled on `changeRepositoryEntry` (`dashboard/store_arcade_repository_task.go:109`):

- **Enter a step** (`enterRepositoryPR`), before the step's first write to GitHub. It refuses unless all of this holds **at that moment**: the stored `Claim` is the caller's; live mode, the product still has the repository, it is still allowed (`canonicalRepositoryTarget`), and the issue is published; and, for every step but `reviewer`, the card is in `REVIEW`, no run of it is `STARTED` or `RUNNING`, and its latest attempt is the record's `Attempt`. For `reviewer` a `Number` is needed instead of those card conditions: the card may have moved on. **If it refuses or cannot be stored, no further GitHub call is made.**
- **Record a result** (`recordRepositoryPR`): `Commit`, `Link`, `Number`, or `failed` with its `Fail`. It needs only the caller's `Claim`, because something that exists on GitHub must be recorded whatever changed meanwhile. A result is stored before the next step is entered.

If a result cannot be stored either, the record stays `working` and is shown as interrupted after 2 minutes. The next try finds what exists.

| Step | What is done | On **Try again** |
|---|---|---|
| claim | Refused while a click is `working` and younger than 2 minutes, or when the row of §2 that fits has no button. Of two clicks one wins; the other gets the current section. Checks `seen` against the stored `Digest` when there is a `Commit`, and the reviewer rule (§3.5). | A new `Claim` |
| check | Look for a pull request of our account from the record's branch or, without a record, from the names of rounds 1 to 5. An open one is **adopted** (below). Then `prepareRepositoryChange`; another digest than `seen` stops with "The files changed since you looked." and the new list. | Skipped when `Commit` is set for the latest attempt |
| commit | One `POST git/trees` on the pinned commit's tree, each file's text in the request, `sha: null` for a deleted one. GAOS reads the new tree back and compares it with the pinned tree plus the changes: **it must be equal, or nothing goes further.** Then `POST git/commits`, parent = the pinned commit. `Commit` is stored before the branch step begins. | The same |
| branch | Below | The same |
| pull | `POST pulls`, `draft: false`, after looking for one from this branch in any state. An open one is adopted; for a closed one the number is recorded, and §2 shows it as closed. | The same |
| reviewer | `POST pulls/{n}/requested_reviewers`. The answer's list decides whether it worked. If not, `State` is `open`, `Step` stays `reviewer`, `Fail` says why. | Only this step |

Until **branch**, GitHub shows nothing: a commit without a branch is invisible and expires.

**The branch** is made **at our commit**, in one step; there is no push. Name: `gaos/issue-<number>-<title>`, the title through the store's `slug`, cut at 40 characters, hyphens at both ends removed, left out when nothing remains. "Unit tests for GetAgeCategory" gives `gaos/issue-251-unit-tests-for-getagecategory`.

GAOS first repeats the checks for CI files and for "private" (§3.3), then reads the branch. Then:

| What GAOS finds | What it does |
|---|---|
| The branch is at `Commit` | It is ours. Go on; `Link` becomes `unknown` unless it is known already |
| The branch is at another commit | Stop, `branch-taken`: "The branch … already exists with other work in it. Rename or delete it on GitHub, then try again." GAOS never moves or deletes a branch |
| No branch | Read the issue's and the repository's node ids (`GET issues/{n}`, `GET repos/{o}/{r}`) and call the GraphQL mutation `createLinkedBranch(issueId, oid: Commit, name, repositoryId)`, the one behind GitHub's own "Create a branch" on an issue. Then the next table |

| After the mutation | What GAOS does |
|---|---|
| It answered with a branch, and the branch is at `Commit` | `Link` is `linked` |
| No answer, or an answer with a branch that cannot be read yet | Read the branch up to 3 times, 1 s apart. At `Commit`: `Link` is `unknown`. Still nothing: stop, `no-answer`; the next try starts from the first table |
| It answered with an error, or without a branch | `POST git/refs` at `Commit`, `Link` is `refused`. If that answers 422, read the branch once more and use the first table |

The fallback is there because two things about the mutation are **not documented and not tried yet**: which token permission it needs, and whether it takes a commit no branch has. Either way the operator gets a branch and a pull request, and the section says whether the branch is linked. The first live check settles it. If GitHub refuses, the choice between staying with the fallback and the other order (§7) goes to the operator.

**Adopting** an open pull request, after a lost answer or a lost record: `Number`, `Branch` and `Author` come from GitHub, `Commit` is its head. `Attempt`, `Files` and `Link` stay as recorded, or are 0, empty and `unknown` when the record was lost; the section then says "It is not known which attempt its files come from." The step goes on to `reviewer`, which does nothing when the reviewer is already asked.

**A rework.** When the card ran again, its latest attempt differs from the record's. A click then starts over, unless the check step adopts an open pull request: `Commit`, `Files`, `Digest` and `Number` are cleared, `Round` goes up by one if a branch step had begun, and the new branch name ends in `-r2`. This is also the way after a pull request was closed without a merge. The section says "The earlier branch … is still on GitHub." After round 5 it stops: "Too many branches for this card."

**The issue.** GitHub acts on "Closes" only when a pull request goes into the repository's default branch. So the body says `Closes #251` when the source branch is the default one, and `Refs #251` otherwise. The section adds one sentence: "Merging it closes issue #251.", or "Issue #251 must be closed by hand, because develop is not the default branch." With `Link` `refused`: "GitHub refused to link the branch to the issue." With `unknown`: "It is not known whether the branch is linked to the issue."

**Titles.** The pull request's title and the commit's first line are the task's title with a space after each `@` and `#` that stands before a letter or digit, `GH-` before a digit as `GH `, `://` as `: //`, and `[ ]` as `( )`. A title can then mention nobody, refer to no other issue and skip no check. The commit message's second paragraph is `Refs #251`.

**The body** is the repository's own template, read at the pinned commit: the first of `.github/pull_request_template.md`, `pull_request_template.md`, `docs/pull_request_template.md`, `.github/pull_request_template/pull_request_template.md`, in any letter case, at most 32 KiB. GAOS's text goes directly under the first Markdown heading containing "deskripsi" or "description". The first line under that heading that is wholly one pair of round brackets, like `(masukkan di sini)`, is removed. Without such a heading the text goes on top; without a template it is the body. Everything else stays as it is and **every box stays unticked**: GAOS cannot vouch for one. This is more than the text on top because the team's reviewers read the description under its heading.

GAOS's text, in Indonesian under a "deskripsi" heading and in English otherwise:

> Closes #251
>
> An AI agent made this change from issue #251. GAOS did not build it or run its tests.
>
> - `pkg/utils/age/age_test.go` (new)

No tool advertisement or attribution footer is added, by the team's rule. The agent's own reply is not copied: it is text the agent controls.

**The writer** wraps a second `ghWriter` made from the issue token's configuration (`newGHWriter`, `dashboard/githubwrite.go:164`). It reuses `refSHA`, `commit`, `createCommit`, `repoDefault`, `repoPrivate` and `post`, and shows only the methods this feature needs: the wrapped `updateRef`, `deleteRef` and `closePR` cannot be reached. New methods, in a new file: the tree and blob reads, the tree with deletions, the read-back, the node ids, the linked branch, the plain branch, the pull request that is not a draft, the lookup with state and author, the reviewer request. The branch methods take only a name that starts with `gaos/issue-` and is neither the default nor the source branch. `createRef` and `createCatalogRef` keep their own guards. The auto-fix's token and switch are not used.

### 3.5 The reviewer

New setting `GAOS_REPOSITORY_PR_REVIEWER`, one GitHub login. Empty means the feature is off. An invalid login is reported at boot and also means off. 

**One account for both.** An instance may name the issue token's own login, ignoring case. The operator wants this on one of the two instances, and it is a choice made by writing the name, never a default. GitHub accepts no review request, approval or "request changes" from a pull request's own author. So the `reviewer` step is then done without a call to GitHub, and the section says "Opened and reviewed by octo-writer. GitHub allows only comments on one's own pull request." GAOS's reviewer still starts from the pull request event and already falls back to a comment when its account is the author's (`authorIsOther`, `dashboard/prreview.go:1044`). Its token must then belong to that account and still be another token than the issue token (`dashboard/githubissues.go:26`).

**Does GAOS's own reviewer start?** Requesting a reviewer only fills a field on GitHub. GAOS's review starts from the `pull_request` event, as for every pull request: `handle` (`dashboard/prflow.go:600`) takes an open, non-draft one from an owner, member or collaborator, in a repository linked to the product. The organisation behind the first repository sends these events to Brain Town (checked on GitHub, 2026-12-23). The event may also plan an "E2E automation" card (`dashboard/prflow.go:98`), by the product's own role settings; this design changes nothing there. If no review starts, **Review now** on the Pull requests page is the way, when the pull request is listed there. The live check (§6) covers this.

**It may request changes.** BR-61 lets the reviewer only comment on a pull request "opened by GAOS", because the revision loop answers it (BR-69). Nobody answers here: the loop does not start (the `ai-assisted` label is not set, and `gaosOpened` knows only the auto-fix's records, `dashboard/prrevision.go:169`), and it stays off (D-151). So this pull request is treated as a person's, which is what the code does today: a finding of medium or worse requests changes. With one account for both roles it comments only. BR-61 gains the sentence "A pull request opened from a repository card is reviewed as a person's." No code changes.

### 3.6 Reason codes

`Fail` is one of these. GitHub's own text is never stored or shown.

| Code | When | Sentence |
|---|---|---|
| `token-refused` | 403 or 404 on a write, not a rate limit | "GitHub refused the issue token. It needs Contents: write and Pull requests: write on <repository>." |
| `token-invalid` | 401 | "GitHub did not accept the issue token. It may have expired." |
| `rate-limited` | 429, or a 403 that is a rate limit | "GitHub asked GAOS to slow down. Try again in a few minutes." |
| `no-answer` | no answer, 5xx, or the 90 s are over | "GitHub did not answer in time." The next try reads what exists before it writes. |
| `github-error` | any other status, or errors in a GraphQL answer when the plain branch also failed | "GitHub refused this step." |
| `reviewer-refused` | 422 on the reviewer, or a list without them | "GitHub did not accept <login> as a reviewer. They need access to the repository." |
| `files-changed` | another digest | "The files changed since you looked. Check the list again." |
| `change-refused` | a rule of §3.3 | the rule's sentence, from the list that is read again |
| `worker-unread` | the worker's files could not be read | the reason of §2 |
| `tree-differs` | the tree read back is not the expected one | "GitHub stored something else than the files GAOS sent. Nothing was published." |
| `branch-taken`, `too-many-rounds` | §3.4 | §3.4 |
| `not-allowed-now` | a condition for entering a step no longer holds | "The card moved, ran again, or its repository is no longer enabled." |

GAOS **cannot** know the token's write permissions without writing, so a missing one is reported by the first click, not by a disabled button.

### 3.7 Refreshing

`<section id="tmResult-KEY">` is in the timing sheet of **every** repository card, empty outside the situations of §2, so that a sheet left open from Working to Review has a place to put it. It is also in `timing-refresh` when that sends the rest of the sheet, that is, when the card moved. There it is a placeholder with `hx-trigger="load"` on `GET /ui/repository-result/{id}/{taskId}`.

That GET reads the state of a pull request with a `Number` from GitHub (kept for 30 s), answers from the record alone when it is `working` or `failed` with a `Commit`, and otherwise prepares the change. Only the `working` answer asks again, after 2 s, and only while the sheet is open and the tab visible, as `tm-live` does. Focus: when the button that had the focus is gone, the section's heading takes it.

### 3.8 Who may do it

- `GET`: any signed-in back-office account (`requireBO`), like the sheet.
- `POST`: accounts on the auto-fix admin list that are not read-only (`autoFixAdmin`), as for **Review now** (`dashboard/reviewnow.go:177`), a smaller action. Not only the person who created the card.
- A cross-site request is refused by the existing `crossOriginOK` (`dashboard/auth.go:720`), and a replay view writes nothing.

### 3.9 The timeline event

The event catalog is closed (BR-05) and gains nothing. The record's changes are written with the existing `RepositoryIssueState` event, whose text says "Repository pull request: open", whose `Rule` is `pr-working`, `pr-failed` or `pr-open`, whose `Version` is the pull request's number or 0, and whose `Actor` is **the person who clicked**, not the card's creator as in `repositoryIssueEvent`. The fold ignores that event (`dashboard/fold.go:166`). A record is never written without an event (`persistRepositoryBatch`), so each stored step and result gives one. The event text of the results names the short commit id and the first 12 characters of the digest, so the timeline still says what was published when the record is gone.

The receipt route answers with the raw entries as JSON (`dashboard/handlers_repository_task.go:274`). It leaves the new field out.

## 4. Security

| Threat | Answer |
|---|---|
| The agent plants a program in `.git/config`, a hook, a filter or an fsmonitor | No git command uses the checkout's `.git` (§3.1). TC-1361 plants one of each and checks that none ran, and that a plain `git status` does run it |
| The agent plants a link to a secret of the worker | `os.Root` does not leave the folder, symlinks are not followed, hard links are refused |
| **The agent's code runs in CI before anyone has read it** | Refused for a repository with any CI file, checked before both writes that start CI, on every try. A CI system that leaves no file in the repository is not seen (L5) |
| The agent's reply names another branch, repository or issue | None is read from the reply. All come from GAOS's record |
| The agent puts a credential in the code | Added lines and paths are screened. This finds known shapes, not every secret; an encoded one passes. Only private repositories are written to, and the section says that nobody has read the files |
| The agent changes CI, ownership or the next agent's instructions, or hides text | Refused (§3.3) |
| A write token reaches the worker or the agent | GAOS alone holds it. The worker gets the grant and paths |
| The files change between the look and the click, or permission is withdrawn between two tries | The digest, the read-back, and the conditions checked before every write (§3.4) |
| Someone else's branch is overwritten | A branch is only created, never moved, forced or deleted; the writer has no method for it |
| A person mistakes this for a tested change | The body says that GAOS built and tested nothing |

**The token.** The issue token gains Contents: write and Pull requests: write. A leak is therefore worse than before: it could push to any unprotected branch of the repositories in the token's list, the source branch included, merge pull requests where the rules allow it, and GAOS's guards do not bind a thief. It stays a file only the dashboard reads. `deploy/README.md` says to limit the token to the enabled repositories, to give it an expiry date, never to give it Workflows or Administration, and to protect the source branches where the GitHub plan allows it. The operator chose one token for the issue and the pull request; a second token of the same account would limit a leak of one file but not of the dashboard, which reads both. D-154 records this as an accepted risk.

After a change of ai-manager's admin key, older checkouts answer `bad-grant`; the section says "The worker refused GAOS's key for this checkout. Run the card again."

## 5. The change list and phases

**Phase 1, workspace repository** (one pull request, deployed first; files stay under its 200-line limit)

| File | Change |
|---|---|
| `apps/ai-cli-common/workspace/checkout.go`, `checkout_list.go` (new) | reading and hashing; listing with the clean Git folder |
| `apps/ai-cli-common/workspace/checkout_test.go`, `checkout_hostile_test.go` (new) | TC-1361 |
| `apps/ai-cli-common/workspace/git_source.go` | the grant check becomes a function shared with `JobPath` |
| `apps/ai-cli-common/httpapi/handlers_checkout.go`, `handlers_checkout_test.go` (new) | the handler and its error codes |
| `apps/ai-claude-cli/internal/server/server.go`, `adminauth.go` and its test | the route, bearer only |
| `apps/ai-manager/internal/server/server.go`, `handlers_workspaces_provision.go` and its test | the pass-through |
| `apps/ai-claude-cli/internal/server/docs/*`, `apps/ai-manager/internal/server/docs/*` | generated API documentation |

Done when `go vet ./... && go test ./...` pass in the three apps, and after the deploy the route answers `bad-grant` to a wrong grant.

**Phases 2 to 5, GAOS** (one pull request; each phase ends with `cd dashboard && go vet ./... && go test ./...` passing)

| Phase | File | Change |
|---|---|---|
| 2 | `dashboard/repository_change.go`, `repository_change_test.go` (new) | the comparison, the rules, the digest, the kept result; TC-1362, TC-1363 |
| 2 | `dashboard/aimanager_admin.go` | the checkout call, with an 8 MiB answer limit instead of 1 MiB |
| 2 | `dashboard/repository_dispatch.go`, `runner.go` | the shared workspace id, vendor and grant |
| 2 | `dashboard/egress.go`, `egress_test.go` | the fine-grained token shape, asserted in the existing detector test |
| 2 | `dashboard/githubissuepr.go` (new), `github.go`, `githubissues.go` | the narrow writer and its reads; the larger limit for a tree; the setting; the branch name |
| 3 | `dashboard/repository_pr.go`, `repository_pr_test.go` (new) | the record, the steps, the sentences, the body; TC-1364 to TC-1367, TC-1369 |
| 3 | `dashboard/githubissuepr.go` | the writes |
| 3 | `dashboard/repository_task.go`, `store_arcade_repository_task.go` | the `PR` field; the two operations |
| 3 | `dashboard/traffic.go`, `traffic_test.go` | what follows `heads` is traced as `{ref}`, as BR-66 asks; today a branch name can be stored. Asserted in the existing path test |
| 4 | `dashboard/handlers_repository_pr.go`, `handlers_repository_pr_test.go` (new) | the two routes and the view; TC-1368 |
| 4 | `dashboard/main.go`, `auth_test.go`, `handlers_repository_task.go` | the routes, the receipt without the field |
| 4 | `dashboard/timing.go`, `handlers_bo.go`, `templates/needs.html`, `static/app.css`, `static/app.js` | the section in the sheet and in its refresh; focus |
| 4 | `dashboard/cardrepo.go`, `templates/repository_task.html`, `static/board.js` | the card's link |
| 5 | `deploy/stacks/dashboard.env.example`, `deploy/README.md` | the setting and the token |
| 5 | `pustaka/docs/product/`: `decision-log.html`, `brd.html`, `open-questions.html` (OQ-40), `qa-test-plan.html`; `pustaka/docs/changelog.html`, `pustaka/docs/assets/toc.js`, `assets/toc/product.js`; `README.md`, `.claude/rules/qa-test-plan.md`, `deploy/check-workspace.sh` | the registers |

Phase 5 is done when `cd pustaka && go run . check ./docs` and `deploy/check-workspace.sh` pass. Counts, from 1,183 Go tests, 1,351 cases, 152 decision entries and 80 rules: 8 Go tests are new in GAOS, and 10 cases, so **1,191 Go tests, 1,361 cases, 153 entries, 81 rules**.

BR-81: "GAOS sends an agent's repository change to a forge only on an administrator's click, only the files the administrator was shown, only to a new `gaos/issue-` branch, never into a repository with a CI file, and never merges it."

## 6. Tests and rollout

| Case | Test | Asserts |
|---|---|---|
| TC-1361 | `TestAHostileCheckoutRunsNothing` and the tests beside it, workspace repository | hostile config (fsmonitor, filter, hook path, pager), `.gitattributes` and `.git/info/exclude` run nothing and hide nothing, with a control that runs; hashes equal `git hash-object`; an ignored folder of 30,000 files costs nothing; symlink, hard link, nested `.git`, pipe, each limit and code; git is killed at the deadline; the lock is free during the read |
| TC-1362 | `TestTheChangeIsWhatDiffersFromThePinnedCommit` | new, changed, deleted, mode change, ignored, tracked although ignored, submodule, unchanged symlink, too large and truncated trees, content that changed between two reads; two requests share one read, a click reads anew; an answer over 1 MiB |
| TC-1363 | `TestAnUnsafeChangeIsRefusedWhole` | every row of the table in §3.3, one path for each entry in the two letter cases; a CI file of each kind on each of the three commits, an unreadable branch or list; a public repository; a deletion for each path rule; `token = getToken()` passes, a quoted secret and each known shape do not; an old secret line does not refuse, a new one does, and its text is in no answer or log |
| TC-1364 | `TestAClickOpensOnePullRequest` | the requests and their order against a fake GitHub; `draft: false`, base, reviewer; the card stays in Review; the event names who clicked |
| TC-1365 | `TestTwoClicksOpenOnePullRequest` | at the same time, one after the other; a restart in the middle shows **Try again** after 2 minutes, stops polling and continues |
| TC-1366 | `TestTryAgainContinues` | a failure at each step, an answer lost after GitHub did the work, and a record that cannot be stored: no step is done twice and nothing is written to GitHub after a failed store; a rework gets the `-r2` branch, or finds the open pull request; a lost record finds it too; between two tries the repository is withdrawn, unlinked, the card moves or runs, a CI file appears, or the repository becomes public: nothing more is written; withdrawn during `POST pulls`: the number is recorded all the same; closed and run again: a new round; the reviewer request alone works on a Done card |
| TC-1367 | `TestABranchThatIsNotOursIsLeftAlone` | another commit, the default and source branch, the prefix; every row of the two tables in §3.4; the writer offers no update, delete or close; a tree that reads back different stops before the branch |
| TC-1368 | `TestWhoMayOpenAPullRequest` | signed out, read-only, not an admin, cross-site, replay, another product's card, not in Review, reviewer missing or invalid; reviewer equal to the author, in another letter case: no request is sent, the pull request opens, the section says so; each row of §2 and their order; a sheet open from Working to Review gets the section; the receipt has no new field |
| TC-1369 | `TestThePullRequestBodyUsesTheTemplate` | places and letter cases, both languages, the bracket line, no heading, no template, no box ticked, no footer; `Closes` and `Refs`; a hostile title |
| TC-1370 | manual, in a browser | each state of §2 in both themes, 360 px, keyboard only, a screen reader hears one message per change, long and non-Latin titles, 50 long paths |

**Order:** (1) phase 1 on the workers and ai-manager. (2) The issue token gets Contents: write and Pull requests: write. (3) GAOS, with `GAOS_REPOSITORY_PR_REVIEWER` set. (4) The live check. Going back to an older GAOS is safe, but it **drops the new field when it next writes that record**. After that, the check step finds an open pull request by its branch name; a branch without a pull request stops with "already exists".

**Live check:** the operator clicks once on a finished test card. Expected: the branch under Development on the issue (this settles the two open facts about the mutation), author and reviewer as set, the body in the repository's template, and a review posted by GAOS's reviewer.

## 7. Alternatives

- **The agent pushes and opens the pull request.** Rejected: it needs a write token beside code the agent runs, and the click would come after the fact.
- **The worker runs `git diff` with a cleaned config.** Rejected: safe only while the list of dangerous settings is complete.
- **The worker keeps a second, clean clone.** Rejected: another copy to keep, for what one GitHub request answers.
- **Create the branch at the pinned commit, then push.** Rejected for now: one more write and one more state, two pushes for CI, and an empty branch when the second fails. It is the next choice if GitHub refuses to link a branch at a new commit.
- **Show the diff before the click.** Not now. The repository is private, it has no CI, nothing is merged by the click, and GitHub shows a diff better.
- **Read the workflows and judge which would run the code with secrets**, as the auto-fix does. Rejected: see §3.3. Every event, filter, permission and runner it does not know would be a hole.

## 8. Limits and non-goals

- L1. A repository whose `.gitattributes` changes line endings at checkout would show those files as changed. The first enabled one has no such file (checked 2026-12-23).
- L2. When the source branch moved on and conflicts, GitHub says so on the pull request. GAOS does not rebase.
- L3. A secret in a shape no detector knows is not found.
- L4. The secret rule can still refuse harmless code, such as a quoted test value of 12 characters given to a name with "token" in it. The operator then makes the pull request by hand.
- L5. CI that is set up outside the repository and follows pushes, such as a Jenkins job without a `Jenkinsfile`, is not seen. The operator should enable only repositories where that is acceptable.
- L6. An ordinary job of the same worker could change a waiting checkout (OQ-47). The click then publishes what the section showed, which is no longer only the card's own work.
- N1. No merge, and the card does not move when the pull request is merged.
- N2. A change made after the pull request was opened is not added to it. While it is open, the card gets no second one.
- N3. GitHub only. No new event type, task status or schema statement.
- N4. No automatic opening.
- N5. No repository with CI (§3.3). That is the next step if the operator wants it.
