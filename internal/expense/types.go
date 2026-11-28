package expense

import (
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type CreateRequest struct {
	// EditedAt is when the device made the record, RFC 3339; every field
	// starts with it as its edit time (ADR-0004). Absent means now.
	EditedAt *string `json:"edited_at,omitempty"`
	// ID is the web's pick for the new record (ADR-0004); absent, the
	// service picks one.
	ID          *string `json:"id,omitempty"`
	CategoryID  *string `json:"category_id,omitempty"`
	Amount      float64 `json:"amount"`
	Currency    string  `json:"currency"`
	Description string  `json:"description"`
	Notes       *string `json:"notes,omitempty"`
	ExpenseDate string  `json:"expense_date"`
	// Time is when on ExpenseDate it happened, HH:mm in the owner's zone;
	// absent for a record without a time (#28).
	Time         *string `json:"time,omitempty"`
	Priority     string  `json:"priority"`
	Status       string  `json:"status"`
	IsDebt       bool    `json:"is_debt"`
	SourceRuleID *string `json:"source_rule_id,omitempty"`
}

// UpdateRequest is an edit, merged field by field (ADR-0004).
type UpdateRequest struct {
	// EditedAt is when the device made the edit, RFC 3339, for every field
	// it carries; capped at now. Absent means now.
	EditedAt *string `json:"edited_at,omitempty"`
	// Carried names the fields the write carries, by their JSON names; the
	// rest are untouched. Nil means every field, absent ones as empty: a
	// whole-record edit, as a write without edited_at always is.
	Carried     map[string]bool `json:"-"`
	CategoryID  *string         `json:"category_id,omitempty"`
	Amount      float64         `json:"amount"`
	Currency    string          `json:"currency"`
	Description string          `json:"description"`
	Notes       *string         `json:"notes,omitempty"`
	ExpenseDate string          `json:"expense_date"`
	// Time is when on ExpenseDate it happened, HH:mm in the owner's zone;
	// absent for a record without a time (#28).
	Time         *string `json:"time,omitempty"`
	Priority     string  `json:"priority"`
	Status       string  `json:"status"`
	IsDebt       bool    `json:"is_debt"`
	SourceRuleID *string `json:"source_rule_id,omitempty"`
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
