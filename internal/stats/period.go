package stats

import (
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// dateRange is a closed range of calendar dates, both at UTC midnight.
type dateRange struct {
	start, end time.Time
}

// validPeriodKind reports whether kind is one of the periods the budget
// reads: day, week or month.
func validPeriodKind(kind string) bool {
	switch kind {
	case "day", "week", "month":
		return true
	}
	return false
}

// parseWeekStart reads a request's week_start: "sunday", or "monday",
// which is also what leaving it out means.
func parseWeekStart(s string) (time.Weekday, error) {
	switch s {
	case "", "monday":
		return time.Monday, nil
	case "sunday":
		return time.Sunday, nil
	}
	return 0, fmt.Errorf("week_start must be sunday or monday")
}

// weekShift is how many days a week of weekStart begins before Monday:
// the shift that lets date_trunc, whose weeks start on Monday, bucket
// another start's weeks. Only a week bucket is shifted.
func weekShift(kind string, weekStart time.Weekday) int32 {
	if kind == "week" && weekStart == time.Sunday {
		return 1
	}
	return 0
}

// periodRanges is the day, week (from weekStart, Monday or Sunday) or
// month containing anchor and the period immediately before it.
func periodRanges(kind string, anchor time.Time, weekStart time.Weekday) (current, previous dateRange, err error) {
	anchor = dateOnly(anchor)
	switch kind {
	case "day":
		previousDay := anchor.AddDate(0, 0, -1)
		return dateRange{start: anchor, end: anchor},
			dateRange{start: previousDay, end: previousDay}, nil
	case "week":
		offset := (int(anchor.Weekday()) - int(weekStart) + 7) % 7 // weekStart is 0
		start := anchor.AddDate(0, 0, -offset)
		return dateRange{start: start, end: start.AddDate(0, 0, 6)},
			dateRange{start: start.AddDate(0, 0, -7), end: start.AddDate(0, 0, -1)}, nil
	case "month":
		start := time.Date(anchor.Year(), anchor.Month(), 1, 0, 0, 0, 0, time.UTC)
		previousStart := start.AddDate(0, -1, 0)
		return dateRange{start: start, end: start.AddDate(0, 1, -1)},
			dateRange{start: previousStart, end: start.AddDate(0, 0, -1)}, nil
	}
	return dateRange{}, dateRange{}, fmt.Errorf("period must be day, week or month")
}

// daysInRange counts both ends of a closed range.
func daysInRange(r dateRange) int {
	return daysBetween(r.start, r.end)
}

// daysBetween counts both ends of the range from through to.
func daysBetween(from, to time.Time) int {
	return int(dateOnly(to).Sub(dateOnly(from)).Hours()/24) + 1
}

// bucketIndex is where the bucket starting at start falls when buckets of
// kind begin at firstStart. start must already be a bucket start.
func bucketIndex(kind string, firstStart, start time.Time) int {
	switch kind {
	case "day":
		return daysBetween(firstStart, start) - 1
	case "week":
		return daysBetween(firstStart, start) / 7
	case "month":
		return (start.Year()-firstStart.Year())*12 + int(start.Month()-firstStart.Month())
	}
	return -1
}

func dateOnly(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func formatDate(t time.Time) string {
	return t.Format("2006-01-02")
}

func pgDate(t time.Time) pgtype.Date {
	return pgtype.Date{Time: t, Valid: true}
}
