# Hide secrets in a pull request's text before a review reads it

- **Status:** Approved (revision 2)
- **Target:** v0.138.0, D-183, amends BR-32 and L-4 for one packet part
- **Asked by:** the operator, 2026-12-25

## Problem

A reviewer card's packet carries the pull request's title, description and diff as one part,
`.gaos/packet/context/pull-request.md` (`dashboard/prreview.go:545-556`). The egress pass (`Screen`,
`dashboard/egress.go`) refuses the whole dispatch when a detector matches it. Two things are wrong.

1. **It blocks a review for a value nobody added.** A diff shows unchanged lines around a change. When one of
   them holds a password, the pull request cannot be reviewed at all, and its author can do nothing about it.
2. **It misses the value somebody did add.** `env-assignment` is anchored to the start of a line and allows only
   blanks before the name (`dashboard/egress.go`, the detector table). An added line of a diff starts with `+` and
   a removed one with `-`, so `+  password: hunter2hunter2` is sent. Confirmed with a probe on 2026-12-25.

Measured on 60 real pull requests (35,533 diff lines): the assignment shape, allowing a diff marker, matches 2
lines, both unchanged lines of YAML files. Hiding values therefore costs almost no readable code.

## Decision

GAOS hides the value of an assignment that looks like a password, as `***`, in the title, the description and the
diff, when it reads the pull request (`readContext`, `dashboard/prflow.go`). A line that holds a **known key or token
shape** (every detector of the table but `env-assignment`: private keys, forge, cloud and model tokens, a URL with a
password) is left as it is, and the egress pass, which runs on the result, refuses the dispatch as before: such a
value is almost surely real, and a person must see it.

### What is hidden

`hideLine` in `dashboard/secretmask.go` works on one line without its diff marker. `hideInFiles` applies it to each
file's patch before `renderDiffN` joins them, the text after a hunk header included; `hideInText` to the title and the
description. No line is added or removed, and the marker stays. The expressions are in the file; the table of
`TestHideLine` is the contract.

| Rule | Where | What goes |
|---|---|---|
| Quoted: a name with a secret word, `:` `=` `:=` `=>` `==` `!=`, a quoted text of 6 or more characters | every file | the quoted text; to the end of the line when the quote does not close there |
| Bare, at the start of a line | not in source files (`sourceExts`) | the rest of the line |
| `name=value` inside a line | every file; in a source file only a value with a digit and no `.`, `(`, `[`, `{` | the value |
| `Bearer value` of 16 or more characters | every file | the value |

A whole value `${NAME}` stays. In a source file an unquoted value is code and is never hidden, so an author cannot
hide a statement: what goes is a quoted text.

### What follows from a hidden value

1. The reviewer gets a part of GAOS's own, `.gaos/packet/context/hidden-values.md`, with the number and what `***`
   means. It is apart from the pull request's text and says that a similar sentence there is data.
2. A value on an **added** line: GAOS adds the places, as `path:line`, to the review it posts, and tells the product's
   default recipient (`tell`). Neither depends on the model or on a policy.
3. A change with such a line does not count as read whole (`prContext.Whole`), so its review is `partial` at best,
   never `clean`, and clears no earlier block (`dashboard/reviewverdict.go:57-71`, `dashboard/rereview.go:757`).
4. The log gets the numbers, once, never a value or a name.

### Also changed

- `private-key-block` also matches an encrypted key and a PGP block, for every packet.
- `Screen` accepts an assignment whose value is `***`; `screenBody` accepts `${NAME}`, so a review can show the fix.

### Files

`dashboard/`: `secretmask.go`, `secretmask_test.go` (TC-1540 lines, TC-1541 patches, TC-1542 end to end), `prflow.go`,
`prreview.go`, `egress.go`, `reviewbacktest.go`. `pustaka/docs/`: `product/brd.html` (BR-32), `product/decision-log.html`,
`product/qa-test-plan.html`, `changelog.html`, `integrations/pr-agents.html`, the counts and the version.

## Measured

The finished functions over the patches of 60 real pull requests and the 2 blocked ones, 36,603 lines: one value
hidden (in a file that two of the samples share), no code hidden, no packet refused.

## Alternatives

- **Hide keys and tokens too** (revision 1). Hiding a key's first line lets the rest of it out, and nobody sees it.
- **Add the diff marker to the detector and go on refusing.** Closes gap 2 and makes problem 1 worse.
- **Hide in every packet part.** Other parts are GAOS's or an operator's; a secret there is a mistake to stop.

## Risks

- **A value in a shape no rule knows is sent**, as today: on the line after its name, without a quote in a source file,
  shorter than six characters, behind a name without a secret word, `--password value`, the content of a credential
  file such as `.netrc`.
- **A defect in a hidden value is not seen.** The review says so by not being clean when the line was added.
- After a restart between the turn and the post the places are not known any more, and the line is not added.

## Non-goals

The unit-test builder's, the fixer's and the triager's parts; the screens on what GAOS posts (`screenBody`); removing
a secret from a repository.
