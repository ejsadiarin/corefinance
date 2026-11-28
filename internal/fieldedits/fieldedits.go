// Package fieldedits keeps the per-field edit times that let an expense or
// income merge writes from several devices field by field (ADR-0004): a
// write applies to a field only when its edit time is at least the one
// stored for that field, so the latest edit of each field wins.
package fieldedits

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrBadEditTime is an edited_at that isn't an RFC 3339 time.
var ErrBadEditTime = errors.New("edited_at must be an RFC 3339 time")

// EditTime is the edit time of a write: the device's, capped at now so a
// fast clock can't win forever; now when the write carries none.
func EditTime(raw *string, now time.Time) (time.Time, error) {
	if raw == nil {
		return now, nil
	}
	at, err := time.Parse(time.RFC3339Nano, *raw)
	if err != nil {
		return time.Time{}, ErrBadEditTime
	}
	if at.After(now) {
		return now, nil
	}
	return at, nil
}

// Times maps a field's API name to its last edit time. A field with none
// has never been edited since edit times were kept, so any write wins it.
type Times map[string]time.Time

// Parse reads the stored field_edited_at column.
func Parse(raw []byte) (Times, error) {
	t := Times{}
	if len(raw) == 0 {
		return t, nil
	}
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, fmt.Errorf("field edit times: %w", err)
	}
	return t, nil
}

// Wins reports whether a write made at at applies to field; an equal edit
// time applies, so a resend of the same edit is harmless.
func (t Times) Wins(field string, at time.Time) bool {
	return !at.Before(t[field])
}

// With is t with each of fields edited at at, in the column's form.
func (t Times) With(fields []string, at time.Time) []byte {
	next := make(Times, len(t)+len(fields))
	for f, v := range t {
		next[f] = v
	}
	for _, f := range fields {
		next[f] = at.UTC()
	}
	b, err := json.Marshal(next)
	if err != nil {
		panic(err) // a map of times always marshals
	}
	return b
}

// Carried is the set of top-level keys a JSON write carries, lowercased:
// encoding/json fills a field whatever the key's case.
func Carried(body []byte) (map[string]bool, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, err
	}
	carried := make(map[string]bool, len(fields))
	for k := range fields {
		carried[strings.ToLower(k)] = true
	}
	return carried, nil
}
