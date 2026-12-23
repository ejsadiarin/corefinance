package outlook

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func on(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

// steady is an owner who spends 300 on each Monday, Wednesday and Friday and
// 1,200 on each Saturday, 2,100 a week, for the 30 weeks before today, a
// Wednesday whose week began on Sunday the 20th.
func steady() Input {
	in := Input{Today: on("2026-12-23"), WeekStart: time.Sunday, OnHand: 30000, Dismissed: map[string]bool{}}
	for d := on("2026-12-20").AddDate(0, 0, -7*30); d.Before(on("2026-12-20")); d = d.AddDate(0, 0, 1) {
		amount := map[time.Weekday]float64{time.Monday: 300, time.Wednesday: 300, time.Friday: 300, time.Saturday: 1200}[d.Weekday()]
		if amount > 0 {
			in.Expenses = append(in.Expenses, Expense{ID: "s" + day(d), Day: d, Amount: amount, Category: "food"})
		}
	}
	return in
}

func (in *Input) spend(date string, amount float64) string {
	id := fmt.Sprintf("x%d", len(in.Expenses))
	in.Expenses = append(in.Expenses, Expense{ID: id, Day: on(date), Amount: amount, Description: "thing " + id, Category: "food"})
	return id
}

func kinds(o Outlook) (out []string) {
	for _, n := range o.Nudges {
		out = append(out, n.Kind)
	}
	return out
}

func TestTodayComesFromTheUsualWeekNotTodaysIncome(t *testing.T) {
	in := steady()
	o := Compute(in)
	assert.Equal(t, "usual", o.Today.Basis)
	assert.Equal(t, 2100.0, o.Today.WeekBudget)
	// 2,100 over Wednesday to Saturday.
	assert.Equal(t, 525.0, o.Today.Budget)
	assert.Equal(t, 525.0, o.Today.Left)

	// What was spent earlier in the week comes off the days left.
	in.spend("2026-12-21", 900)
	in.spend("2026-12-23", 100)
	o = Compute(in)
	assert.Equal(t, 300.0, o.Today.Budget)
	assert.Equal(t, 200.0, o.Today.Left)
	assert.Equal(t, 1100.0, o.Today.WeekLeft)
}

func TestTodayIsCappedByWhatTheMoneyCarries(t *testing.T) {
	in := steady()
	in.OnHand, in.Plan.Savings, in.Bills = 9000, 5000, 1000
	o := Compute(in)
	assert.Equal(t, "money", o.Today.Basis)
	assert.Equal(t, 3000.0, o.Money.Free)
	assert.Equal(t, 700.0, o.Today.WeekBudget) // 100 a day
	// Spending today doesn't move today's budget.
	before := o.Today.Budget
	in.spend("2026-12-23", 60)
	in.OnHand -= 60
	assert.Equal(t, before, Compute(in).Today.Budget)

	in.OnHand = 0
	assert.Zero(t, Compute(in).Today.Budget)
}

func TestAShortHistoryUsesTheMoneyAlone(t *testing.T) {
	in := Input{Today: on("2026-12-23"), WeekStart: time.Monday, OnHand: 3000}
	in.spend("2026-12-10", 500)
	o := Compute(in)
	assert.Equal(t, "new", o.Today.Basis)
	assert.Nil(t, o.Today.UsualDay)
	assert.Equal(t, 700.0, o.Today.WeekBudget)
	assert.Nil(t, o.Forecast.Week)
	assert.Nil(t, o.Money.LastsDays)

	empty := Compute(Input{Today: on("2026-12-23")})
	assert.Zero(t, empty.Today.Budget)
	assert.Empty(t, empty.Nudges)
}

func TestOneBigDayDoesNotMoveTheUsualWeek(t *testing.T) {
	in := steady()
	in.spend("2026-11-18", 40000)
	assert.Equal(t, 2100.0, Compute(in).Today.WeekBudget)
}

func TestBillsAndTripsAreNotHabit(t *testing.T) {
	in := steady()
	in.Expenses = append(in.Expenses, Expense{ID: "bill", Day: on("2026-12-21"), Amount: 1300, Rule: true})
	in.spend("2026-12-22", 2000)
	in.Trips = []Trip{{ID: "t", Name: "Elyu", Start: on("2026-12-22"), End: on("2026-12-24"), Budget: 3000}}
	o := Compute(in)
	assert.Zero(t, o.Today.WeekSpent)
	require.Len(t, o.Trips, 1)
	trip := o.Trips[0]
	assert.Equal(t, "on", trip.State)
	assert.Equal(t, 1000.0, trip.Left)
	assert.Equal(t, 500.0, trip.LeftDay) // today and tomorrow
	assert.Equal(t, 1000.0, o.Money.Trips)
	assert.Empty(t, kinds(o))
}

func TestForecastIsARangeFromThePast(t *testing.T) {
	in := steady()
	in.spend("2026-12-02", 500)
	f := Compute(in).Forecast
	require.NotNil(t, f.Week)
	assert.Equal(t, 2100.0, f.Week.Mid)
	assert.LessOrEqual(t, f.Week.Low, f.Week.Mid)
	assert.GreaterOrEqual(t, f.Week.High, f.Week.Mid)
	assert.Equal(t, "2026-12-31", f.MonthEnds)
	require.NotNil(t, f.Month)
	assert.Greater(t, f.Month.Mid, f.MonthSpent)
	assert.InDelta(t, 30000-(f.Month.Mid-f.MonthSpent), f.Left.Mid, 0.01)

	// On the month's last day nothing is ahead.
	in.Today = on("2026-12-31")
	f = Compute(in).Forecast
	assert.Equal(t, f.MonthSpent, f.Month.High)
}

func TestTripOverItsBudget(t *testing.T) {
	in := steady()
	for _, d := range []string{"2026-12-17", "2026-12-18", "2026-12-19"} {
		in.spend(d, 1300)
	}
	tickets := in.spend("2026-12-17", 1040)
	flight := in.spend("2026-11-01", 100)
	in.Trips = []Trip{{ID: "t", Name: "La Union", Start: on("2026-12-17"), End: on("2026-12-19"), Budget: 3000,
		Override: map[string]bool{tickets: false, flight: true, "s2026-12-18": false, "s2026-12-19": false}}}
	o := Compute(in)
	trip := o.Trips[0]
	assert.Equal(t, 4000.0, trip.Spent)
	assert.Equal(t, "over", trip.State)
	assert.Len(t, trip.Expenses, 7) // four in, three left out
	require.NotEmpty(t, o.Nudges)
	assert.Equal(t, "trip_over", o.Nudges[0].Kind)
	assert.Equal(t, "₱4,000 spent of ₱3,000, so ₱1,000 over. That is about ₱1,333 a day.", o.Nudges[0].Body)

	in.Dismissed["trip-over:t"] = true
	assert.NotContains(t, kinds(Compute(in)), "trip_over")
	in.Dismissed = map[string]bool{}
	in.Today = on("2027-01-10")
	assert.NotContains(t, kinds(Compute(in)), "trip_over")
}

func TestFastSpending(t *testing.T) {
	in := steady()
	assert.NotContains(t, kinds(Compute(in)), "fast")
	in.spend("2026-12-21", 1500)
	in.spend("2026-12-23", 900)
	o := Compute(in)
	require.Equal(t, []string{"fast"}, kinds(o))
	assert.Equal(t, "₱2,400 spent in 3 days", o.Nudges[0].Title)
	assert.Equal(t, "Mon ₱1,500, Tue ₱0, Wed ₱900. That is about ₱800 a day; your usual is ₱300.", o.Nudges[0].Body)

	// The quiet Sunday after is still the same occasion.
	in.Today = on("2026-12-26")
	in.spend("2026-12-26", 4000)
	key := Compute(in).Nudges[0].Key
	in.Today = on("2026-12-27")
	assert.Equal(t, key, Compute(in).Nudges[0].Key)
}

func TestSalaryIsSharedOutOnce(t *testing.T) {
	in := steady()
	in.Incomes = []Income{{ID: "old", Day: on("2026-10-27"), Amount: 9000, Kind: "salary"}, {ID: "pay", Day: on("2026-11-27"), Amount: 15000, Kind: "salary"}}
	s := Compute(in).Plan.Salary
	require.NotNil(t, s)
	assert.Equal(t, []float64{7500, 3750, 750, 3000}, []float64{s.Everyday, s.Savings, s.Invest, s.Fun})

	// Savings that cover a typical month share more with investing.
	in.Plan.Savings = 12000
	assert.Equal(t, Split{50, 15, 15, 20}, Compute(in).Plan.Split)
	in.Plan.Split = &Split{40, 30, 20, 10}
	p := Compute(in).Plan
	assert.True(t, p.Custom)
	assert.Equal(t, 4500.0, p.Salary.Savings)

	in.Dismissed["salary:pay"] = true
	assert.Nil(t, Compute(in).Plan.Salary)
}

func TestMoneyLowAndNegative(t *testing.T) {
	in := steady()
	in.OnHand = 2000
	assert.Contains(t, kinds(Compute(in)), "low")
	in.Plan.Savings = 2500
	o := Compute(in)
	assert.Contains(t, kinds(o), "negative")
	assert.NotContains(t, kinds(o), "low")
}

func TestPeopleWhoOwe(t *testing.T) {
	in := steady()
	in.Owed = []Owed{
		{Name: "Zel", Description: "Beer", Day: on("2026-11-27"), Amount: 295},
		{Name: "hannah ", Description: "Beer", Day: on("2026-11-27"), Amount: 295},
		{Name: "Hannah", Description: "Tea", Day: on("2026-12-18"), Amount: 175},
		{Name: "New", Description: "Today", Day: on("2026-12-23"), Amount: 999},
	}
	o := Compute(in)
	require.Len(t, o.Owed, 3)
	assert.Equal(t, 470.0, o.Owed[1].Total)
	require.Equal(t, []string{"owed"}, kinds(o))
	assert.Equal(t, "2 people owe you ₱765", o.Nudges[0].Title)

	in.Dismissed["owed:hannah:2026-12-18"] = true
	o = Compute(in)
	assert.Equal(t, "Zel owes you ₱295", o.Nudges[0].Title)
	// A new share brings Hannah back.
	in.Owed = append(in.Owed, Owed{Name: "Hannah", Day: on("2026-12-19"), Amount: 50})
	assert.Equal(t, "2 people owe you ₱815", Compute(in).Nudges[0].Title)
}

func TestHabits(t *testing.T) {
	h := Compute(steady()).Habits
	require.Len(t, h.Weekdays, 7)
	assert.Equal(t, 1200.0, h.Weekdays[time.Saturday])
	assert.Zero(t, h.Weekdays[time.Sunday])
	require.NotNil(t, h.TypicalMonth)
	assert.InDelta(t, 9000, *h.TypicalMonth, 900)
	require.Len(t, h.Categories, 1)
	assert.Equal(t, "food", h.Categories[0].Name)
}
