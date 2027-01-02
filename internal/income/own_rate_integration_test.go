package income

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/testutil"
)

// Dollars changed at a money changer (ADR-0007): saved at the provider's
// rate, then set to the pesos received, then given back.
func TestUpdate_OwnConversion_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	provider := &countingRates{}
	h := NewHandler(NewServiceWithRates(db.New(pool), provider))
	owner, id := uuid.New(), uuid.New()
	rec := postIncome(h, owner, `{"id": "`+id.String()+`", "edited_at": "`+t0+`", "amount": 100, "currency": "USD",
		"description": "gift", "date": "2026-11-20", "priority": "want", "status": "posted"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.False(t, decodeIncome(t, rec).OwnRate)
	asked := provider.calls

	put := func(body, rate, php string, own bool) {
		t.Helper()
		rec := putIncome(h, owner, id, body)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		got := decodeIncome(t, rec)
		assert.True(t, decimal.RequireFromString(rate).Equal(got.ExchangeRate), "rate %s", got.ExchangeRate)
		assert.True(t, decimal.RequireFromString(php).Equal(got.AmountPhp), "pesos %s", got.AmountPhp)
		assert.Equal(t, own, got.OwnRate)
	}
	provider.down = true // none of these needs the provider
	put(`{"edited_at": "`+t1+`", "own_conversion": {"amount_php": 5980}}`, "59.8", "5980", true)
	put(`{"edited_at": "`+t1+`", "description": "gift from Sam"}`, "59.8", "5980", true)
	put(`{"edited_at": "`+t1+`", "date": "2026-11-25"}`, "59.8", "5980", true)
	// An edit made before it, arriving late, doesn't undo it.
	put(`{"edited_at": "`+t0+`", "own_conversion": {}}`, "59.8", "5980", true)
	// A whole-record write from a client that doesn't know the field.
	put(`{"amount": 200, "currency": "USD", "description": "gift", "date": "2026-11-25", "priority": "want", "status": "posted"}`, "59.8", "11960", true)
	assert.Equal(t, asked, provider.calls)

	provider.down = false
	put(`{"edited_at": "2026-12-01T00:00:00Z", "own_conversion": null}`, "58", "11600", false)
}

func TestOwnConversion_BadOnesAre400_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewServiceWithRates(db.New(pool), &countingRates{}))
	owner := uuid.New()
	for _, own := range []string{`{"amount_php": 0}`, `{"rate": -1}`, `{"rate": 58, "amount_php": 580}`} {
		rec := postIncome(h, owner, `{"amount": 10, "currency": "USD", "description": "x", "date": "2026-11-20",
			"priority": "want", "status": "posted", "own_conversion": `+own+`}`)
		assert.Equal(t, http.StatusBadRequest, rec.Code, own+rec.Body.String())
	}
	id := seedAt(t, h, owner) // pesos
	rec := putIncome(h, owner, id, `{"edited_at": "`+t1+`", "currency": "USD", "own_conversion": {"amount_php": 0}}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
}
