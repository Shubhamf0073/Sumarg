package student

import "time"

// Absence cutoffs, IST (docs/05 §8): matches parent app rules.
const (
	cutoffToSchool   = 6 * time.Hour
	cutoffFromSchool = 12 * time.Hour
	absenceAheadDays = 30
)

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
	return sinceMidnight < cutoffToSchool
}

func absenceTooFar(day, now time.Time) bool {
	return dateOf(day).After(dateOf(now).AddDate(0, 0, absenceAheadDays))
}

func dateOf(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
