package main

import (
	"strings"
	"time"
	_ "time/tzdata" // the default zone must load whatever the image holds
)

// How a page writes a time (D-160, docs/designs/iso-local-times.md): ISO 8601 with seconds and offset, in the
// deployment's zone and not the browser's, so two people read the same text.

const (
	pageZoneDefault = "Asia/Jakarta"
	// pageTimeLayout prints +00:00 for UTC, where time.RFC3339 prints Z.
	pageTimeLayout = "2006-01-02T15:04:05-07:00"
)

var defaultPageZone = func() *time.Location {
	if l, err := time.LoadLocation(pageZoneDefault); err == nil {
		return l
	}
	return time.FixedZone("WIB", 7*3600)
}()

// pageZone is set once by main, before anything reads it.
var pageZone = defaultPageZone

// pageZoneOf reads GAOS_TIME_ZONE, an IANA name. A wrong one must not take the site down over how a time looks.
func pageZoneOf(name string, logf func(string, ...any)) *time.Location {
	name = strings.TrimSpace(name)
	if name == "" {
		return defaultPageZone
	}
	l, err := time.LoadLocation(name)
	if err != nil || name == "Local" {
		logf("GAOS_TIME_ZONE is not a known zone; using %s", pageZoneDefault)
		return defaultPageZone
	}
	return l
}

// pageTime is unix seconds as a page shows them; "" when there is no time.
func pageTime(sec int64) string {
	if sec <= 0 {
		return ""
	}
	return time.Unix(sec, 0).In(pageZone).Format(pageTimeLayout)
}

// capResets is when the daily caps start again: the next 00:00 UTC, in the page's zone.
func capResets(now int64) string {
	const day = 24 * 3600
	return pageTime((now/day + 1) * day)
}
