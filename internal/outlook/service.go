package outlook

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/ejsadiarin/corefinance/internal/category"
	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/helper"
	"github.com/ejsadiarin/corefinance/internal/stats"
)

type Service struct {
	queries *db.Queries
	pool    *pgxpool.Pool
	stats   *stats.Service
}

func NewService(queries *db.Queries, pool *pgxpool.Pool, s *stats.Service) *Service {
	return &Service{queries: queries, pool: pool, stats: s}
}

// noTable says err is a table its migration hasn't made yet. The budget
// must show without a plan until the owner runs it.
func noTable(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42P01" // undefined_table
}

var (
	salaryID    = categoryID("salary")
	allowanceID = categoryID("allowance")
)

func categoryID(name string) uuid.UUID {
	c, ok := category.ByName(category.Incomes, name)
	if !ok {
		panic("outlook: no income category " + name)
	}
	return c.ID
}

func date(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

// Outlook reads what Compute needs and answers it.
func (s *Service) Outlook(ctx context.Context, userID uuid.UUID, weekStart time.Weekday) (Outlook, error) {
	today, err := s.stats.Today(ctx, userID)
	if err != nil {
		return Outlook{}, err
	}
	in := Input{Today: today, WeekStart: weekStart, Dismissed: map[string]bool{}}
	money, err := s.stats.CurrentTotalMoney(ctx, userID)
	if err != nil {
		return Outlook{}, fmt.Errorf("money on hand: %w", err)
	}
	in.OnHand = money.TotalMoney.InexactFloat64()

	until := today.AddDate(0, 0, carryDays)
	bills, err := s.stats.RuleBills(ctx, userID, today, until)
	if err != nil {
		return Outlook{}, err
	}
	in.Bills = bills.InexactFloat64()

	expenses, err := s.queries.ListOutlookExpenses(ctx, db.ListOutlookExpensesParams{UserID: userID, Until: date(until)})
	if err != nil {
		return Outlook{}, fmt.Errorf("expenses: %w", err)
	}
	for _, e := range expenses {
		x := Expense{ID: e.ID.String(), Day: e.ExpenseDate.Time.UTC(), Amount: e.OwnerAmountPhp.InexactFloat64(),
			Description: e.Description, Category: e.Category, Rule: e.FromRule}
		in.Expenses = append(in.Expenses, x)
	}
	incomes, err := s.queries.ListOutlookIncomes(ctx, db.ListOutlookIncomesParams{UserID: userID, FromDate: date(today.AddDate(-1, 0, 0)), Until: date(today)})
	if err != nil {
		return Outlook{}, fmt.Errorf("incomes: %w", err)
	}
	kinds := map[uuid.UUID]string{salaryID: "salary", allowanceID: "allowance", category.Reimbursement: "reimbursement"}
	for _, i := range incomes {
		x := Income{ID: i.ID.String(), Day: i.Date.Time.UTC(), Amount: i.AmountPhp.InexactFloat64(), Description: i.Description}
		if i.CategoryID.Valid {
			x.Kind = kinds[uuid.UUID(i.CategoryID.Bytes)]
		}
		in.Incomes = append(in.Incomes, x)
	}
	owed, err := s.queries.ListUnpaidShares(ctx, userID)
	if err != nil {
		return Outlook{}, fmt.Errorf("unpaid shares: %w", err)
	}
	for _, o := range owed {
		in.Owed = append(in.Owed, Owed{ID: o.ID.String(), ExpenseID: o.ExpenseID.String(), Name: o.Name, Description: o.Description,
			Day: o.ExpenseDate.Time.UTC(), Amount: o.AmountPhp.InexactFloat64()})
	}
	if err := s.readPlan(ctx, userID, &in); err != nil && !noTable(err) {
		return Outlook{}, err
	}

	// A planned expense counts as a bill ahead, unless its trip has it.
	_, inTrip := tripsOf(in)
	for _, e := range in.Expenses {
		if e.Day.After(today) && !inTrip[e.ID] {
			in.Bills += e.Amount
		}
	}
	return Compute(in), nil
}

func (s *Service) readPlan(ctx context.Context, userID uuid.UUID, in *Input) error {
	plan, err := s.queries.GetMoneyPlan(ctx, userID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("plan: %w", err)
	}
	if err == nil {
		in.Plan = Plan{Savings: plan.Savings.InexactFloat64(), Investments: plan.Investments.InexactFloat64()}
		if plan.EverydayPct.Valid {
			in.Plan.Split = &Split{Everyday: int(plan.EverydayPct.Int16), Savings: int(plan.SavingsPct.Int16),
				Invest: int(plan.InvestPct.Int16), Fun: int(plan.FunPct.Int16)}
		}
	}
	trips, err := s.queries.ListTrips(ctx, userID)
	if err != nil {
		return fmt.Errorf("trips: %w", err)
	}
	overrides, err := s.queries.ListTripExpenses(ctx, userID)
	if err != nil {
		return fmt.Errorf("trip expenses: %w", err)
	}
	byTrip := map[uuid.UUID]map[string]bool{}
	for _, o := range overrides {
		if byTrip[o.TripID] == nil {
			byTrip[o.TripID] = map[string]bool{}
		}
		byTrip[o.TripID][o.ExpenseID.String()] = o.Included
	}
	for _, t := range trips {
		in.Trips = append(in.Trips, Trip{ID: t.ID.String(), Name: t.Name, Start: t.StartDate.Time.UTC(), End: t.EndDate.Time.UTC(),
			Budget: t.Budget.InexactFloat64(), Override: byTrip[t.ID]})
	}
	keys, err := s.queries.ListNudgeDismissals(ctx, userID)
	if err != nil {
		return fmt.Errorf("dismissals: %w", err)
	}
	for _, k := range keys {
		in.Dismissed[k] = true
	}
	return nil
}

// PlanRequest replaces the plan. Without a split, the recommended one.
type PlanRequest struct {
	Savings     decimal.Decimal `json:"savings"`
	Investments decimal.Decimal `json:"investments"`
	Split       *Split          `json:"split"`
}

var maxAmount = decimal.New(1, 11)

func checkBalance(d decimal.Decimal, name string) error {
	if d.IsNegative() || d.GreaterThanOrEqual(maxAmount) {
		return helper.BadRequest("%s must be zero or more", name)
	}
	return nil
}

func (s *Service) SavePlan(ctx context.Context, userID uuid.UUID, r PlanRequest) error {
	if err := errors.Join(checkBalance(r.Savings, "savings"), checkBalance(r.Investments, "investments")); err != nil {
		return helper.BadRequest("savings and investments must be zero or more")
	}
	p := db.SaveMoneyPlanParams{UserID: userID, Savings: r.Savings.Round(2), Investments: r.Investments.Round(2)}
	if x := r.Split; x != nil {
		for _, v := range []int{x.Everyday, x.Savings, x.Invest, x.Fun} {
			if v < 0 || v > 100 {
				return helper.BadRequest("each part of the split must be 0 to 100 percent")
			}
		}
		if x.Everyday+x.Savings+x.Invest+x.Fun != 100 {
			return helper.BadRequest("the split must add up to 100 percent")
		}
		pct := func(v int) pgtype.Int2 { return pgtype.Int2{Int16: int16(v), Valid: true} }
		p.EverydayPct, p.SavingsPct, p.InvestPct, p.FunPct = pct(x.Everyday), pct(x.Savings), pct(x.Invest), pct(x.Fun)
	}
	return s.queries.SaveMoneyPlan(ctx, p)
}

// SalaryRequest says what was moved out of a salary.
type SalaryRequest struct {
	IncomeID    uuid.UUID       `json:"income_id"`
	Savings     decimal.Decimal `json:"savings"`
	Investments decimal.Decimal `json:"investments"`
}

// MoveSalary adds what was moved to the balances and settles the salary's
// nudge. Sent again it adds nothing.
func (s *Service) MoveSalary(ctx context.Context, userID uuid.UUID, r SalaryRequest) error {
	if checkBalance(r.Savings, "") != nil || checkBalance(r.Investments, "") != nil {
		return helper.BadRequest("savings and investments must be zero or more")
	}
	income, err := s.queries.GetIncome(ctx, db.GetIncomeParams{ID: r.IncomeID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return helper.BadRequest("that income is not one of yours")
	}
	if err != nil {
		return err
	}
	if r.Savings.Add(r.Investments).GreaterThan(income.AmountPhp) {
		return helper.BadRequest("more was moved than the salary holds")
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		n, err := q.DismissNudge(ctx, db.DismissNudgeParams{UserID: userID, Key: "salary:" + r.IncomeID.String()})
		if err != nil || n == 0 {
			return err
		}
		return q.AddToMoneyPlan(ctx, db.AddToMoneyPlanParams{UserID: userID, Savings: r.Savings.Round(2), Investments: r.Investments.Round(2)})
	})
}

func (s *Service) Dismiss(ctx context.Context, userID uuid.UUID, key string) error {
	if key == "" || len(key) > 300 {
		return helper.BadRequest("key must name a nudge")
	}
	_, err := s.queries.DismissNudge(ctx, db.DismissNudgeParams{UserID: userID, Key: key})
	return err
}

type TripRequest struct {
	Name      string          `json:"name"`
	StartDate string          `json:"start_date"`
	EndDate   string          `json:"end_date"`
	Budget    decimal.Decimal `json:"budget"`
}

// maxTripDays bounds a trip, so a mistyped year is refused.
const maxTripDays = 366

func (r TripRequest) check() (name string, start, end time.Time, err error) {
	name = strings.TrimSpace(r.Name)
	if name == "" || len([]rune(name)) > 80 {
		return "", start, end, helper.BadRequest("name must be 1 to 80 characters")
	}
	start, err1 := time.Parse(time.DateOnly, r.StartDate)
	end, err2 := time.Parse(time.DateOnly, r.EndDate)
	if err1 != nil || err2 != nil {
		return "", start, end, helper.BadRequest("start_date and end_date must be YYYY-MM-DD")
	}
	if end.Before(start) || days(start, end) > maxTripDays {
		return "", start, end, helper.BadRequest("a trip must end on or after its first day, within a year")
	}
	if !r.Budget.IsPositive() || r.Budget.GreaterThanOrEqual(maxAmount) {
		return "", start, end, helper.BadRequest("budget must be more than zero")
	}
	return name, start, end, nil
}

func (s *Service) CreateTrip(ctx context.Context, userID uuid.UUID, r TripRequest) (uuid.UUID, error) {
	name, start, end, err := r.check()
	if err != nil {
		return uuid.Nil, err
	}
	t, err := s.queries.CreateTrip(ctx, db.CreateTripParams{UserID: userID, Name: name, StartDate: date(start), EndDate: date(end), Budget: r.Budget.Round(2)})
	return t.ID, err
}

func (s *Service) UpdateTrip(ctx context.Context, userID, id uuid.UUID, r TripRequest) error {
	name, start, end, err := r.check()
	if err != nil {
		return err
	}
	_, err = s.queries.UpdateTrip(ctx, db.UpdateTripParams{ID: id, UserID: userID, Name: name, StartDate: date(start), EndDate: date(end), Budget: r.Budget.Round(2)})
	if errors.Is(err, pgx.ErrNoRows) {
		return helper.ErrNotFound
	}
	return err
}

func (s *Service) DeleteTrip(ctx context.Context, userID, id uuid.UUID) error {
	return found(s.queries.DeleteTrip(ctx, db.DeleteTripParams{ID: id, UserID: userID}))
}

func (s *Service) SetTripExpense(ctx context.Context, userID, trip, expense uuid.UUID, included bool) error {
	return found(s.queries.SetTripExpense(ctx, db.SetTripExpenseParams{TripID: trip, ExpenseID: expense, UserID: userID, Included: included}))
}

func found(n int64, err error) error {
	if err == nil && n == 0 {
		return helper.ErrNotFound
	}
	return err
}
