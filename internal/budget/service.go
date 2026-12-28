package budget

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"

	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/rates"
)

type Transactioner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

type Service struct {
	queries db.Querier
	db      Transactioner
	rates   rates.Provider
}

func NewService(queries db.Querier, db Transactioner) *Service {
	return NewServiceWithRates(queries, db, rates.PHPOnly{})
}

// NewServiceWithRates validates imported currencies against the provider.
func NewServiceWithRates(queries db.Querier, db Transactioner, provider rates.Provider) *Service {
	return &Service{queries: queries, db: db, rates: provider}
}

func (s *Service) checkImportCurrency(ctx context.Context, currency string) error {
	c := rates.Normalize(currency)
	if c == "PHP" {
		return nil
	}
	return rates.Supports(ctx, s.rates, c)
}

// PriorityGroups returns the hardcoded reference data for priority groups.
func (s *Service) PriorityGroups() []PriorityGroup {
	return []PriorityGroup{
		{ID: "need", Name: "Need", Description: "Essential expenses"},
		{ID: "want", Name: "Want", Description: "Non-essential expenses"},
		{ID: "savings", Name: "Savings", Description: "Savings and investments"},
	}
}

// importedConversion trusts a file's conversion fields for non-PHP rows and
// falls back to rate 1 for PHP. A non-PHP row without them predates ADR-0003
// and is refused rather than fetched again.
func importedConversion(
	amount decimal.Decimal,
	currency string,
	rate decimal.Decimal,
	amountPHP decimal.Decimal,
	rateDate pgtype.Date,
	recordDate pgtype.Date,
) (rates.Conversion, error) {
	c := rates.Normalize(currency)
	if c == "PHP" {
		return rates.Conversion{
			Currency:  c,
			Rate:      decimal.NewFromInt(1),
			AmountPHP: amount.Round(2),
			RateDate:  recordDate.Time,
		}, nil
	}
	if !rate.IsPositive() || !amountPHP.IsPositive() || !rateDate.Valid {
		return rates.Conversion{}, fmt.Errorf("%w: %s", ErrLegacyCurrency, c)
	}
	return rates.Conversion{
		Currency:  c,
		Rate:      rate,
		AmountPHP: amountPHP,
		RateDate:  rateDate.Time,
	}, nil
}
