package rates

import (
	"context"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func dec(s string) decimal.Decimal   { return decimal.RequireFromString(s) }
func decp(s string) *decimal.Decimal { d := dec(s); return &d }

func assertConversion(t *testing.T, c Conversion, rate, php, date string, own bool) {
	t.Helper()
	assert.True(t, dec(rate).Equal(c.Rate), "rate %s", c.Rate)
	assert.True(t, dec(php).Equal(c.AmountPHP), "pesos %s", c.AmountPHP)
	assert.Equal(t, date, c.RateDate.Format("2006-01-02"))
	assert.Equal(t, own, c.Own)
}

// The owner's pesos are kept to the centavo, though the rate they give
// doesn't divide evenly, and no provider is asked for a rate.
func TestConvertOwn_KeepsThePesosExactly(t *testing.T) {
	c, err := ConvertOwn(context.Background(), nil, "usd", day("2026-07-12"), dec("3"), &Own{AmountPHP: decp("100.01")})
	require.NoError(t, err)
	assertConversion(t, c, "33.33666667", "100.01", "2026-07-12", true)

	c, err = ConvertOwn(context.Background(), nil, "USD", day("2026-07-12"), dec("100"), &Own{Rate: decp("59.8")})
	require.NoError(t, err)
	assertConversion(t, c, "59.8", "5980", "2026-07-12", true)
}

func TestConvertOwn_Refuses(t *testing.T) {
	for name, tc := range map[string]struct {
		currency string
		own      Own
	}{
		"both":           {"USD", Own{AmountPHP: decp("1"), Rate: decp("1")}},
		"zero pesos":     {"USD", Own{AmountPHP: decp("0")}},
		"under a cent":   {"USD", Own{AmountPHP: decp("0.001")}},
		"negative rate":  {"USD", Own{Rate: decp("-1")}},
		"too many pesos": {"USD", Own{Rate: decp("9999999999")}},
		"a peso record":  {"PHP", Own{Rate: decp("2")}},
	} {
		_, err := ConvertOwn(context.Background(), nil, tc.currency, day("2026-07-12"), dec("1000"), &tc.own)
		assert.ErrorIs(t, err, ErrBadOwn, name)
	}
}

func TestConvertForUpdate_OwnRate(t *testing.T) {
	ctx := context.Background()
	mine := Existing{Currency: "USD", Date: day("2026-07-12"), RateDate: day("2026-07-12"),
		Amount: dec("3"), Rate: dec("33.33666667"), AmountPHP: dec("100.01"), Own: true}

	// A new date keeps the pesos; there is no provider to ask.
	c, err := ConvertForUpdate(ctx, nil, mine, "USD", day("2026-07-20"), dec("3"), nil)
	require.NoError(t, err)
	assertConversion(t, c, "33.33666667", "100.01", "2026-07-20", true)

	// A new amount keeps the rate.
	c, err = ConvertForUpdate(ctx, nil, mine, "USD", day("2026-07-12"), dec("6"), nil)
	require.NoError(t, err)
	assertConversion(t, c, "33.33666667", "200.02", "2026-07-12", true)

	// A new currency, or giving it up, asks the provider again.
	_, err = ConvertForUpdate(ctx, nil, mine, "EUR", day("2026-07-12"), dec("3"), nil)
	assert.ErrorIs(t, err, ErrRateUnavailable)
	_, err = ConvertForUpdate(ctx, nil, mine, "USD", day("2026-07-12"), dec("3"), &Own{})
	assert.ErrorIs(t, err, ErrRateUnavailable)

	// Giving up what it never had keeps the fixed rate (ADR-0003).
	theirs := mine
	theirs.Own = false
	c, err = ConvertForUpdate(ctx, nil, theirs, "USD", day("2026-07-12"), dec("3"), &Own{})
	require.NoError(t, err)
	assertConversion(t, c, "33.33666667", "100.01", "2026-07-12", false)

	// Another device made it pesos: the record is at 1, not refused.
	c, err = ConvertForUpdate(ctx, nil, mine, "PHP", day("2026-07-12"), dec("3"), &Own{Rate: decp("59")})
	require.NoError(t, err)
	assertConversion(t, c, "1", "3", "2026-07-12", false)
}
