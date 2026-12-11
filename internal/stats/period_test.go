package stats

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPeriodRanges_WeekFollowsItsStart(t *testing.T) {
	wed := time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC)
	sun := time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name                       string
		anchor                     time.Time
		start                      time.Weekday
		from, to, prevFrom, prevTo string
	}{
		{"Monday weeks", wed, time.Monday, "2026-11-16", "2026-11-22", "2026-11-09", "2026-11-15"},
		{"Sunday weeks", wed, time.Sunday, "2026-11-15", "2026-11-21", "2026-11-08", "2026-11-14"},
		{"a Sunday starts its own Sunday week", sun, time.Sunday, "2026-11-15", "2026-11-21", "2026-11-08", "2026-11-14"},
		{"a Sunday ends its Monday week", sun, time.Monday, "2026-11-09", "2026-11-15", "2026-11-02", "2026-11-08"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cur, prev, err := periodRanges("week", tc.anchor, tc.start)
			require.NoError(t, err)
			assert.Equal(t, []string{tc.from, tc.to, tc.prevFrom, tc.prevTo},
				[]string{formatDate(cur.start), formatDate(cur.end), formatDate(prev.start), formatDate(prev.end)})
		})
	}
}

func TestParseWeekStart(t *testing.T) {
	for in, want := range map[string]time.Weekday{"": time.Monday, "monday": time.Monday, "sunday": time.Sunday} {
		got, err := parseWeekStart(in)
		require.NoError(t, err)
		assert.Equal(t, want, got, in)
	}
	_, err := parseWeekStart("friday")
	assert.Error(t, err)
	assert.Equal(t, int32(1), weekShift("week", time.Sunday))
	assert.Equal(t, int32(0), weekShift("week", time.Monday))
	assert.Equal(t, int32(0), weekShift("month", time.Sunday))
}
