package actions

import "time"

// Absence cutoffs, IST (docs/05 §8; fixed in Phase 1, human decision 2026-12-17): a to-school (or both-ways)
// absence for today until 06:00, a from-school one until 12:00. Cancelling follows the same cutoff.
const (
	cutoffToSchool   = 6 * time.Hour
	cutoffFromSchool = 12 * time.Hour
	// absenceAheadDays: how far ahead a parent may mark an absence (human decision 2026-12-17).
	absenceAheadDays = 30
)

// absenceOpen reports whether an absence on day for direction may still be marked or cancelled at now. now is the
// IST wall clock and day an IST date (both as returned by the database: any location, only the fields count).
func absenceOpen(day, now time.Time, direction string) bool {
	today := dateOf(now)
	switch d := dateOf(day); {
	case d.Before(today):
		return false
	case d.After(today):
		return true
	}
	sinceMidnight := now.Sub(time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()))
	if direction == "from_school" {
		return sinceMidnight < cutoffFromSchool
	}
	return sinceMidnight < cutoffToSchool // to_school, both
}

// absenceTooFar reports whether day is more than absenceAheadDays after now's date.
func absenceTooFar(day, now time.Time) bool {
	return dateOf(day).After(dateOf(now).AddDate(0, 0, absenceAheadDays))
}

func dateOf(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
