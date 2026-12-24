package main

// What a posted review found, kept as data (D-163, docs/designs/analytics.md §3). A finding used to exist only
// inside the reviewer's reply, which the start does not load; the Analytics page reads these rows instead.

// TallyFinding is one posted finding that cites a coding policy.
type TallyFinding struct {
	Code string `json:"c"`
	Path string `json:"p,omitempty"` // at most 300 bytes
}

// ReviewTally is one posted reviewer card.
type ReviewTally struct {
	ID, ProductID, Repo string // ID is the card's id; Repo is owner/repo as the card's key has it
	Number, Round       int
	Author              string         // the forge login, "" when not known; never a name
	NoAuthor            bool           // nobody can say any more: final
	Auto                bool           // opened by GAOS or a bot, not by a person
	Catalog             bool           // the review had a policy catalog
	Unread              bool           // an old review whose reply or prompt is gone
	At                  int64          // the end of the card's last run
	Findings            []TallyFinding // at most 100
}
