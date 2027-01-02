package rates

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
)

// Own is a conversion the owner sets themselves (ADR-0007): the pesos that
// really changed hands, or the rate they got. Either gives the other. With
// neither, the record goes back to the provider's rate.
type Own struct {
	AmountPHP *decimal.Decimal `json:"amount_php,omitempty"`
	Rate      *decimal.Decimal `json:"rate,omitempty"`
}

// ErrBadOwn is an own conversion that can't be used.
var ErrBadOwn = errors.New("own_conversion")

var (
	maxOwnPHP  = decimal.New(1, 12) // amount_php is numeric(14,2)
	maxOwnRate = decimal.New(1, 10) // exchange_rate is numeric(18,8)
)

// IsSet reports whether o names pesos or a rate.
func (o *Own) IsSet() bool { return o != nil && (o.AmountPHP != nil || o.Rate != nil) }

// Validate refuses an own conversion no amount could make valid.
func (o *Own) Validate() error {
	if !o.IsSet() {
		return nil
	}
	if o.AmountPHP != nil && o.Rate != nil {
		return fmt.Errorf("%w takes amount_php or rate, not both", ErrBadOwn)
	}
	if o.AmountPHP != nil && !o.AmountPHP.Round(2).IsPositive() {
		return fmt.Errorf("%w.amount_php must be more than 0", ErrBadOwn)
	}
	if o.Rate != nil && !o.Rate.Round(8).IsPositive() {
		return fmt.Errorf("%w.rate must be more than 0", ErrBadOwn)
	}
	return nil
}

// convert is amount at the owner's own pesos or rate. Pesos are kept exactly
// as given; the rate worked out from them is rounded to what is stored.
func (o *Own) convert(currency string, date time.Time, amount decimal.Decimal) (Conversion, error) {
	if err := o.Validate(); err != nil {
		return Conversion{}, err
	}
	c := Conversion{Currency: currency, RateDate: DateOnly(date), Own: true}
	if o.AmountPHP != nil {
		if !amount.IsPositive() {
			return Conversion{}, fmt.Errorf("%w needs an amount more than 0", ErrBadOwn)
		}
		c.AmountPHP = o.AmountPHP.Round(2)
		c.Rate = c.AmountPHP.DivRound(amount, 8)
	} else {
		c.Rate = o.Rate.Round(8)
		c.AmountPHP = amount.Mul(c.Rate).Round(2)
	}
	if !c.Rate.IsPositive() || !c.AmountPHP.IsPositive() ||
		c.Rate.GreaterThanOrEqual(maxOwnRate) || c.AmountPHP.GreaterThanOrEqual(maxOwnPHP) {
		return Conversion{}, fmt.Errorf("%w is out of range for this amount", ErrBadOwn)
	}
	return c, nil
}

// ConvertOwn is Convert, at the owner's own conversion when they set one. That
// needs no rate from the provider, only that it knows the currency. A PHP
// record is always at 1, so it can't have one.
func ConvertOwn(ctx context.Context, provider Provider, currency string, date time.Time, amount decimal.Decimal, own *Own) (Conversion, error) {
	if !own.IsSet() {
		return Convert(ctx, provider, currency, date, amount)
	}
	c := Normalize(currency)
	if c == "PHP" {
		return Conversion{}, fmt.Errorf("%w is only for a currency other than PHP", ErrBadOwn)
	}
	if err := Supports(ctx, provider, c); err != nil {
		return Conversion{}, err
	}
	return own.convert(c, date, amount)
}
