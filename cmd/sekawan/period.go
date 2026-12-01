package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// parsePeriod turns a human time spec into a [since, until) window in local
// time. A zero until means "up to now".
//
// Accepted: today/hari-ini, yesterday/kemarin, week/minggu-ini (last 7 days
// including today), month/bulan-ini, durations such as 90m, 24h, 7d, a date
// (2026-12-01, the whole day), an RFC 3339 timestamp, or Unix seconds.
func parsePeriod(spec string, now time.Time) (since, until time.Time, err error) {
	s := strings.ToLower(strings.TrimSpace(spec))
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch s {
	case "":
		return time.Time{}, time.Time{}, nil
	case "today", "hari-ini", "hariini":
		return midnight, time.Time{}, nil
	case "yesterday", "kemarin":
		return midnight.AddDate(0, 0, -1), midnight, nil
	case "week", "minggu-ini", "mingguini", "7-hari":
		return midnight.AddDate(0, 0, -6), time.Time{}, nil
	case "month", "bulan-ini", "bulanini":
		return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()), time.Time{}, nil
	}
	if strings.HasSuffix(s, "d") {
		if n, convErr := strconv.Atoi(strings.TrimSuffix(s, "d")); convErr == nil && n > 0 {
			return now.Add(-time.Duration(n) * 24 * time.Hour), time.Time{}, nil
		}
	}
	if d, convErr := time.ParseDuration(s); convErr == nil && d > 0 {
		return now.Add(-d), time.Time{}, nil
	}
	if day, convErr := time.ParseInLocation("2006-01-02", s, now.Location()); convErr == nil {
		return day, day.AddDate(0, 0, 1), nil
	}
	if ts, convErr := time.Parse(time.RFC3339, spec); convErr == nil {
		return ts, time.Time{}, nil
	}
	if n, convErr := strconv.ParseInt(s, 10, 64); convErr == nil {
		return time.Unix(n, 0), time.Time{}, nil
	}
	return time.Time{}, time.Time{}, fmt.Errorf("unrecognised time %q (try today, yesterday, week, 24h, 7d or 2026-12-01)", spec)
}

// parseUntil parses an explicit end bound: same specs as parsePeriod, using
// the start of the given window (e.g. until=today means before today's midnight).
func parseUntil(spec string, now time.Time) (time.Time, error) {
	if strings.TrimSpace(spec) == "" {
		return time.Time{}, nil
	}
	since, _, err := parsePeriod(spec, now)
	return since, err
}
