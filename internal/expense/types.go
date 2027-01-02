package expense

import (
	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/rates"
)

type CreateRequest struct {
	// EditedAt is when the device made the record, RFC 3339; every field
	// starts with it as its edit time (ADR-0004). Absent means now.
	EditedAt *string `json:"edited_at,omitempty"`
	// ID is the web's pick for the new record (ADR-0004); absent, the
	// service picks one.
	ID         *string `json:"id,omitempty"`
	CategoryID *string `json:"category_id,omitempty"`
	Amount     float64 `json:"amount"`
	Currency   string  `json:"currency"`
	// OwnConversion is the pesos that really changed hands, or the rate the
	// owner got, for a currency other than PHP (ADR-0007).
	OwnConversion *rates.Own `json:"own_conversion,omitempty"`
	Description   string     `json:"description"`
	Notes         *string    `json:"notes,omitempty"`
	ExpenseDate   string     `json:"expense_date"`
	// Time is when on ExpenseDate it happened, HH:mm in the owner's zone;
	// absent for a record without a time (#28).
	Time         *string `json:"time,omitempty"`
	Priority     string  `json:"priority"`
	Status       string  `json:"status"`
	IsDebt       bool    `json:"is_debt"`
	SourceRuleID *string `json:"source_rule_id,omitempty"`
	// Shares are the parts of this expense the owner fronted for others
	// (#35), in the expense's currency.
	Shares []ShareRequest `json:"shares,omitempty"`
}

// ShareRequest is one share on an expense: free text for who owes it, and
// how much, in the expense's currency. An existing share carries its id.
type ShareRequest struct {
	ID     *string `json:"id,omitempty"`
	Name   string  `json:"name"`
	Amount float64 `json:"amount"`
}

// SetSharePaidRequest marks a share paid or unpaid. Date is the reimbursement
// income's date when paid; absent means today in the owner's zone.
type SetSharePaidRequest struct {
	Paid bool   `json:"paid"`
	Date string `json:"date,omitempty"`
}

// Share is a share on an expense as the API returns it. Paid means a
// reimbursement income is linked; IncomeID names it.
type Share struct {
	ID       uuid.UUID       `json:"id"`
	Name     string          `json:"name"`
	Amount   decimal.Decimal `json:"amount"`
	Paid     bool            `json:"paid"`
	IncomeID *uuid.UUID      `json:"income_id,omitempty"`
}

// ExpenseView is an expense with its shares and the totals the owner's cost reads
// from. PaidBack, StillOwed and OwnerCost are in the expense's currency.
type ExpenseView struct {
	db.Expense
	CategoryName  *string         `json:"category_name"`
	CategoryColor *string         `json:"category_color"`
	CategoryIcon  *string         `json:"category_icon"`
	Shares        []Share         `json:"shares"`
	PaidBack      decimal.Decimal `json:"paid_back"`
	StillOwed     decimal.Decimal `json:"still_owed"`
	OwnerCost     decimal.Decimal `json:"owner_cost"`
}

// UpdateRequest is an edit, merged field by field (ADR-0004).
type UpdateRequest struct {
	// EditedAt is when the device made the edit, RFC 3339, for every field
	// it carries; capped at now. Absent means now.
	EditedAt *string `json:"edited_at,omitempty"`
	// Carried names the fields the write carries, by their JSON names; the
	// rest are untouched. Nil means every field, absent ones as empty: a
	// whole-record edit, as a write without edited_at always is.
	Carried    map[string]bool `json:"-"`
	CategoryID *string         `json:"category_id,omitempty"`
	Amount     float64         `json:"amount"`
	Currency   string          `json:"currency"`
	// OwnConversion is the pesos that really changed hands, or the rate the
	// owner got, for a currency other than PHP (ADR-0007). Carried and
	// empty, the record goes back to the provider's rate.
	OwnConversion *rates.Own `json:"own_conversion,omitempty"`
	Description   string     `json:"description"`
	Notes         *string    `json:"notes,omitempty"`
	ExpenseDate   string     `json:"expense_date"`
	// Time is when on ExpenseDate it happened, HH:mm in the owner's zone;
	// absent for a record without a time (#28).
	Time         *string `json:"time,omitempty"`
	Priority     string  `json:"priority"`
	Status       string  `json:"status"`
	IsDebt       bool    `json:"is_debt"`
	SourceRuleID *string `json:"source_rule_id,omitempty"`
	// Shares is the full new list when carried: existing shares keep their
	// id, new ones have none, and an empty list removes the unpaid ones
	// (#35). Absent leaves the shares as they are.
	Shares []ShareRequest `json:"shares,omitempty"`
}

type ListParams struct {
	StartDate  *string `json:"start_date,omitempty"`
	EndDate    *string `json:"end_date,omitempty"`
	CategoryID *string `json:"category_id,omitempty"`
	Priority   *string `json:"priority,omitempty"`
	Status     *string `json:"status,omitempty"`
	Page       int     `json:"page"`
	PageSize   int     `json:"page_size"`
}

type SearchParams struct {
	Query    string `json:"query"`
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
}

type StatsByCategory struct {
	CategoryID    uuid.UUID       `json:"category_id"`
	CategoryName  string          `json:"category_name"`
	CategoryColor *string         `json:"category_color,omitempty"`
	ExpenseCount  int64           `json:"expense_count"`
	TotalAmount   decimal.Decimal `json:"total_amount"`
}
