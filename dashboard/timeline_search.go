package main

import (
	"strconv"
	"strings"
)

// timelineMaxSearch is how much of the Timeline's search text is read, in runes.
const timelineMaxSearch = 80

// timelineSearch reads the Timeline tab's search: the text to show in the box, and its words in
// lower case. No word means every event.
func timelineSearch(raw string) (query string, words []string) {
	query = strings.TrimSpace(raw)
	if rs := []rune(query); len(rs) > timelineMaxSearch {
		query = strings.TrimSpace(string(rs[:timelineMaxSearch]))
	}
	return query, strings.Fields(strings.ToLower(query))
}

// eventMatches reports whether a Timeline row holds every word, in any order and letter case. It
// reads only what the row shows (number, type, text), so a match can always be seen.
func eventMatches(e Event, words []string) bool {
	if len(words) == 0 {
		return true
	}
	row := strings.ToLower("#" + strconv.Itoa(e.Seq) + " " + string(e.Type) + " " + e.Text)
	for _, w := range words {
		if !strings.Contains(row, w) {
			return false
		}
	}
	return true
}
