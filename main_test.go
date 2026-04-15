package main

import (
	"testing"
	"time"
)

func TestStatsDateRangeWindowUTC(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	// Fixed "now" in New York: 2026-04-10 15:00
	ref := time.Date(2026, 4, 10, 15, 0, 0, 0, loc)
	// Override time used by statsDateRange via short interval from ref — we test window math only.
	from, to, start, endExcl := statsDateRangeAt(ref, loc, 3600)
	if from != "2026-04-10" || to != "2026-04-10" {
		t.Fatalf("from/to: %s %s", from, to)
	}
	// 2026-04-10 00:00 EDT = 2026-04-10 04:00 UTC
	wantStart := time.Date(2026, 4, 10, 4, 0, 0, 0, time.UTC)
	if !start.UTC().Equal(wantStart) {
		t.Fatalf("start UTC: got %v want %v", start.UTC(), wantStart)
	}
	wantEnd := time.Date(2026, 4, 11, 4, 0, 0, 0, time.UTC)
	if !endExcl.UTC().Equal(wantEnd) {
		t.Fatalf("end exclusive UTC: got %v want %v", endExcl.UTC(), wantEnd)
	}
}
