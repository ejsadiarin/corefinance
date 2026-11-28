package fieldedits

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEditTime(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	str := func(s string) *string { return &s }

	at, err := EditTime(nil, now)
	require.NoError(t, err)
	assert.Equal(t, now, at, "none given counts as now")

	at, err = EditTime(str("2026-11-29T19:00:00+08:00"), now)
	require.NoError(t, err)
	assert.True(t, at.Equal(time.Date(2026, 11, 29, 11, 0, 0, 0, time.UTC)))

	at, err = EditTime(str("2026-12-01T00:00:00Z"), now)
	require.NoError(t, err)
	assert.Equal(t, now, at, "a fast clock is capped at now")

	_, err = EditTime(str("yesterday"), now)
	assert.ErrorIs(t, err, ErrBadEditTime)
}

// The stored times may also come from Postgres (to_jsonb(now()) on a skip).
func TestTimesWinsAndWith(t *testing.T) {
	times, err := Parse([]byte(`{"status": "2026-11-29T00:51:32.123456+00:00"}`))
	require.NoError(t, err)
	stored := time.Date(2026, 11, 29, 0, 51, 32, 123456000, time.UTC)

	assert.False(t, times.Wins("status", stored.Add(-time.Second)))
	assert.True(t, times.Wins("status", stored), "a tie applies")
	assert.True(t, times.Wins("amount", time.Time{}.Add(time.Hour)), "a field never edited applies")

	next, err := Parse(times.With([]string{"amount"}, stored.Add(time.Hour)))
	require.NoError(t, err)
	assert.True(t, next["status"].Equal(stored))
	assert.True(t, next["amount"].Equal(stored.Add(time.Hour)))

	empty, err := Parse(nil)
	require.NoError(t, err)
	assert.Empty(t, empty)
}
