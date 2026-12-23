// Package outlook says what the budget means for the days ahead
// (coregateway#242): what can be spent today going by how the owner usually
// spends, what the coming days will likely cost, and what needs doing.
package outlook

import (
	"math"
	"sort"
	"strings"
	"time"
)

const (
	// usualWeeks is how many whole weeks back the usual week is read from,
	// and minWeeks how few still make one.
	usualWeeks = 26
	minWeeks   = 4
	// carryDays is how long spendable money has to last at today's budget.
	carryDays = 30
	// historyDays is how far back the forecast looks, and minWindows how
	// many stretches it needs to say anything.
	historyDays = 364
	minWindows  = 28
	// fastDays is the stretch that fast spending is judged over.
	fastDays = 3
	// owedAfter is how many days a share is left before it is mentioned.
	owedAfter = 3
	// tripShownFor and salaryShownFor are how many days after a trip ends,
	// or a salary comes, it is still worth a nudge.
	tripShownFor   = 14
	salaryShownFor = 35
)

// Expense is one counted expense, at the owner's cost in PHP.
type Expense struct {
	ID          string
	Day         time.Time
	Amount      float64
	Description string
	Category    string
	// Rule marks a recurring rule's entry: a bill, not a habit.
	Rule bool
}

type Income struct {
	ID          string
	Day         time.Time
	Amount      float64
	Description string
	// Kind is "salary", "allowance", "reimbursement" or "".
	Kind string
}

// Owed is one unpaid share.
type Owed struct {
	ID, ExpenseID, Name, Description string
	Day                              time.Time
	Amount                           float64
}

// Split shares out a salary, in percent.
type Split struct {
	Everyday int `json:"everyday"`
	Savings  int `json:"savings"`
	Invest   int `json:"invest"`
	Fun      int `json:"fun"`
}

type Plan struct {
	Savings, Investments float64
	// Split is nil for the recommended one.
	Split *Split
}

type Trip struct {
	ID, Name   string
	Start, End time.Time
	Budget     float64
	// Override says, by expense id, whether it belongs to the trip whatever
	// its date.
	Override map[string]bool
}

// Input is everything an outlook is computed from. Days are UTC midnights
// of the owner's calendar.
type Input struct {
	Today     time.Time
	WeekStart time.Weekday
	OnHand    float64
	// Bills are what recurring rules and planned expenses take over the
	// next carryDays.
	Bills     float64
	Expenses  []Expense
	Incomes   []Income
	Owed      []Owed
	Plan      Plan
	Trips     []Trip
	Dismissed map[string]bool
}

// Outlook is the answer the web shows. Amounts are PHP.
type Outlook struct {
	Date      string     `json:"date"`
	Money     Money      `json:"money"`
	Today     Today      `json:"today"`
	Forecast  Forecast   `json:"forecast"`
	Habits    Habits     `json:"habits"`
	Plan      PlanView   `json:"plan"`
	Trips     []TripView `json:"trips"`
	Owed      []Person   `json:"owed"`
	Nudges    []Nudge    `json:"nudges"`
	NeedsPlan bool       `json:"needs_plan"`
}

type Money struct {
	OnHand      float64 `json:"on_hand"`
	Savings     float64 `json:"savings"`
	Investments float64 `json:"investments"`
	Bills       float64 `json:"bills"`
	Trips       float64 `json:"trips"`
	// Spendable is what is on hand less the balances set aside; Free is
	// that less the bills and trips ahead.
	Spendable float64 `json:"spendable"`
	Free      float64 `json:"free"`
	// LastsDays is how long Spendable lasts at a usual month's pace.
	LastsDays *int `json:"lasts_days"`
}

// Today is the day's budget. Basis says what set it: "usual" (the owner's
// own habit), "money" (there is less than the habit needs) or "new" (too
// little history: the money alone).
type Today struct {
	Budget     float64  `json:"budget"`
	Spent      float64  `json:"spent"`
	Left       float64  `json:"left"`
	Basis      string   `json:"basis"`
	UsualDay   *float64 `json:"usual_day"`
	WeekBudget float64  `json:"week_budget"`
	WeekSpent  float64  `json:"week_spent"`
	WeekLeft   float64  `json:"week_left"`
	WeekEnds   string   `json:"week_ends"`
}

// Range is where spending will likely land: three times in five between
// Low and High, going by the past, with Mid in the middle.
type Range struct {
	Low  float64 `json:"low"`
	Mid  float64 `json:"mid"`
	High float64 `json:"high"`
}

type Forecast struct {
	Week *Range `json:"next_7_days"`
	// Month is the whole month's spending: what is spent and what is ahead.
	Month      *Range  `json:"month"`
	MonthSpent float64 `json:"month_spent"`
	MonthEnds  string  `json:"month_ends"`
	// Left is the spendable money at the month's end with no new income.
	Left *Range `json:"month_end_money"`
	// AllowanceWeek is a usual week's allowance, which Left leaves out.
	AllowanceWeek float64 `json:"allowance_week"`
}

type Habits struct {
	TypicalMonth *float64 `json:"typical_month"`
	// Weekdays is an ordinary day's spending from Sunday on, the biggest
	// days cut down to size so one splurge doesn't make a habit.
	Weekdays   []float64 `json:"weekdays"`
	Categories []Mover   `json:"categories"`
}

// Mover is a category over the last 30 days beside its usual 30.
type Mover struct {
	Name  string  `json:"name"`
	Last  float64 `json:"last_30_days"`
	Usual float64 `json:"usual_30_days"`
}

type PlanView struct {
	Savings     float64 `json:"savings"`
	Investments float64 `json:"investments"`
	Split       Split   `json:"split"`
	Recommended Split   `json:"recommended"`
	Custom      bool    `json:"custom"`
	// CushionMonths is how many typical months the savings cover.
	CushionMonths *float64 `json:"cushion_months"`
	// Salary is the newest one still to be shared out.
	Salary *Salary `json:"salary"`
}

type Salary struct {
	IncomeID    string  `json:"income_id"`
	Date        string  `json:"date"`
	Description string  `json:"description"`
	Amount      float64 `json:"amount"`
	Everyday    float64 `json:"everyday"`
	Savings     float64 `json:"savings"`
	Invest      float64 `json:"invest"`
	Fun         float64 `json:"fun"`
	Key         string  `json:"key"`
}

type TripView struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Start    string        `json:"start_date"`
	End      string        `json:"end_date"`
	State    string        `json:"state"` // "ahead", "on" or "over"
	Budget   float64       `json:"budget"`
	Spent    float64       `json:"spent"`
	Left     float64       `json:"left"`
	PerDay   float64       `json:"per_day"`  // spent on each day so far
	LeftDay  float64       `json:"left_day"` // left for each day still to go
	Expenses []TripExpense `json:"expenses"`
}

// TripExpense is an expense in the trip, or dated within it and left out.
type TripExpense struct {
	ID          string  `json:"id"`
	Date        string  `json:"date"`
	Description string  `json:"description"`
	Amount      float64 `json:"amount"`
	Included    bool    `json:"included"`
}

type Person struct {
	Name  string      `json:"name"`
	Total float64     `json:"total"`
	Since string      `json:"since"`
	Key   string      `json:"key"`
	Items []OwedShare `json:"items"`
}

type OwedShare struct {
	ExpenseID   string  `json:"expense_id"`
	Date        string  `json:"date"`
	Description string  `json:"description"`
	Amount      float64 `json:"amount"`
}

// Compute works the outlook out. It reads no clock and no database.
func Compute(in Input) Outlook {
	today := in.Today
	trips, inTrip := tripsOf(in)
	ordinary, all := series{}, series{}
	var first time.Time
	monthSpent := 0.0
	for _, e := range in.Expenses {
		if e.Day.After(today) {
			continue
		}
		if first.IsZero() || e.Day.Before(first) {
			first = e.Day
		}
		if sameMonth(e.Day, today) {
			monthSpent += e.Amount
		}
		if inTrip[e.ID] {
			continue
		}
		all.add(e.Day, e.Amount)
		if !e.Rule {
			ordinary.add(e.Day, e.Amount)
		}
	}
	for _, i := range in.Incomes {
		// Money back that isn't tied to a share comes off its day.
		if i.Kind == "reimbursement" && !i.Day.After(today) {
			all.add(i.Day, -i.Amount)
			ordinary.add(i.Day, -i.Amount)
			if sameMonth(i.Day, today) {
				monthSpent -= i.Amount
			}
		}
	}
	yesterday := today.AddDate(0, 0, -1)

	money := Money{OnHand: in.OnHand, Savings: in.Plan.Savings, Investments: in.Plan.Investments, Bills: in.Bills}
	for _, t := range trips {
		if t.State != "over" {
			money.Trips += math.Max(0, t.Left)
		}
	}
	money.Spendable = money.OnHand - money.Savings - money.Investments
	money.Free = money.Spendable - money.Bills - money.Trips

	var lasts *Range
	if first.IsZero() {
		first = today
	}
	if lasts = likely(all, first, yesterday, carryDays); lasts != nil && lasts.Mid > 0 {
		days := int(math.Max(0, money.Spendable) * carryDays / lasts.Mid)
		money.LastsDays = &days
	}

	out := Outlook{
		Date:      day(today),
		Today:     todayOf(in, ordinary, first, money),
		Money:     money,
		Trips:     trips,
		Owed:      peopleOf(in),
		NeedsPlan: in.Plan.Savings == 0 && in.Plan.Investments == 0,
	}
	out.Forecast = forecastOf(in, all, first, yesterday, money, monthSpent)
	out.Habits = habitsOf(in, ordinary, inTrip, first, yesterday)
	out.Plan = planOf(in, out.Habits.TypicalMonth)
	out.Nudges = nudgesOf(in, out, ordinary, first)
	round(&out)
	return out
}

func todayOf(in Input, ordinary series, first time.Time, money Money) Today {
	today := in.Today
	start := weekStart(today, in.WeekStart)
	end := start.AddDate(0, 0, 6)
	t := Today{Spent: ordinary.on(today), WeekEnds: day(end)}
	// What the money carries is taken as of this morning, so the budget
	// doesn't move as it is spent.
	carries := math.Max(0, money.Free+t.Spent) / carryDays
	base := carries
	t.Basis = "new"
	if week, ok := usualWeek(ordinary, first, start); ok {
		usual := week / 7
		t.UsualDay = &usual
		t.Basis = "usual"
		base = usual
		if carries < usual {
			t.Basis = "money"
			base = carries
		}
	}
	t.WeekBudget = base * 7
	before := ordinary.between(start, today.AddDate(0, 0, -1))
	t.WeekSpent = before + t.Spent
	t.WeekLeft = t.WeekBudget - t.WeekSpent
	// What the week still has, over the days it has: spending less early
	// leaves more for later, and the other way round.
	t.Budget = math.Max(0, t.WeekBudget-before) / float64(days(today, end))
	t.Left = t.Budget - t.Spent
	return t
}

// usualWeek is the median of the whole weeks before the one starting at
// start.
func usualWeek(s series, first, start time.Time) (float64, bool) {
	var weeks []float64
	for i := 1; i <= usualWeeks; i++ {
		from := start.AddDate(0, 0, -7*i)
		if from.Before(first) {
			break
		}
		weeks = append(weeks, math.Max(0, s.between(from, from.AddDate(0, 0, 6))))
	}
	if len(weeks) < minWeeks {
		return 0, false
	}
	m := quantile(weeks, 0.5)
	return m, m > 0
}

// likely is how much n days cost, going by every run of n days in the last
// year up to last. Nil without enough of them.
func likely(s series, first, last time.Time, n int) *Range {
	if from := last.AddDate(0, 0, 1-historyDays); first.Before(from) {
		first = from
	}
	sums := windows(s, first, last, n)
	if len(sums) < minWindows {
		return nil
	}
	return &Range{Low: math.Max(0, quantile(sums, 0.2)), Mid: math.Max(0, quantile(sums, 0.5)), High: math.Max(0, quantile(sums, 0.8))}
}

func windows(s series, first, last time.Time, n int) []float64 {
	var out []float64
	for d := first; !d.AddDate(0, 0, n-1).After(last); d = d.AddDate(0, 0, 1) {
		out = append(out, s.between(d, d.AddDate(0, 0, n-1)))
	}
	return out
}

func forecastOf(in Input, all series, first, yesterday time.Time, money Money, monthSpent float64) Forecast {
	end := time.Date(in.Today.Year(), in.Today.Month()+1, 0, 0, 0, 0, 0, time.UTC)
	f := Forecast{Week: likely(all, first, yesterday, 7), MonthSpent: monthSpent, MonthEnds: day(end)}
	ahead := &Range{}
	if n := days(in.Today, end) - 1; n > 0 {
		ahead = likely(all, first, yesterday, n)
	}
	if ahead != nil {
		f.Month = &Range{Low: monthSpent + ahead.Low, Mid: monthSpent + ahead.Mid, High: monthSpent + ahead.High}
		have := money.Spendable - money.Trips
		f.Left = &Range{Low: have - ahead.High, Mid: have - ahead.Mid, High: have - ahead.Low}
	}
	allowance := series{}
	var since time.Time
	for _, i := range in.Incomes {
		if i.Kind == "allowance" {
			allowance.add(i.Day, i.Amount)
			if since.IsZero() {
				since = i.Day
			}
		}
	}
	if !since.IsZero() {
		if week, ok := usualWeek(allowance, since, weekStart(in.Today, in.WeekStart)); ok {
			f.AllowanceWeek = week
		}
	}
	return f
}

func habitsOf(in Input, ordinary series, inTrip map[string]bool, first, yesterday time.Time) Habits {
	h := Habits{Categories: []Mover{}, Weekdays: []float64{}}
	from := in.Today.AddDate(0, 0, -7*usualWeeks)
	if from.Before(first) {
		from = first
	}
	if days(from, yesterday) >= 7*minWeeks {
		var each []float64
		for d := from; !d.After(yesterday); d = d.AddDate(0, 0, 1) {
			each = append(each, ordinary.on(d))
		}
		top := quantile(each, 0.95)
		sum, n := [7]float64{}, [7]float64{}
		for i, v := range each {
			w := from.AddDate(0, 0, i).Weekday()
			sum[w] += math.Max(0, math.Min(v, top))
			n[w]++
		}
		for w := range sum {
			h.Weekdays = append(h.Weekdays, sum[w]/n[w])
		}
	}

	// Whole months, trips aside: the first counts only if it is whole.
	var months []float64
	m := time.Date(first.Year(), first.Month(), 1, 0, 0, 0, 0, time.UTC)
	if first.Day() > 7 {
		m = m.AddDate(0, 1, 0)
	}
	if back := time.Date(in.Today.Year(), in.Today.Month()-12, 1, 0, 0, 0, 0, time.UTC); m.Before(back) {
		m = back
	}
	byMonth := map[string]float64{}
	blocks := map[string]*[7]float64{}
	for _, e := range in.Expenses {
		if e.Day.After(in.Today) || inTrip[e.ID] {
			continue
		}
		byMonth[e.Day.Format("2006-01")] += e.Amount
		if e.Category == "" {
			continue
		}
		if ago := days(e.Day, in.Today) - 1; ago < 30*7 {
			if blocks[e.Category] == nil {
				blocks[e.Category] = new([7]float64)
			}
			blocks[e.Category][ago/30] += e.Amount
		}
	}
	for ; m.Before(time.Date(in.Today.Year(), in.Today.Month(), 1, 0, 0, 0, 0, time.UTC)); m = m.AddDate(0, 1, 0) {
		months = append(months, byMonth[m.Format("2006-01")])
	}
	if len(months) >= 2 {
		v := quantile(months, 0.5)
		h.TypicalMonth = &v
	}

	// The 30-day stretches before the last one that the history covers.
	past := min(6, (days(first, in.Today)-30)/30)
	if past >= 2 {
		for name, b := range blocks {
			usual := quantile(append([]float64{}, b[1:1+past]...), 0.5)
			if b[0] > 0 || usual > 0 {
				h.Categories = append(h.Categories, Mover{Name: name, Last: b[0], Usual: usual})
			}
		}
		sort.Slice(h.Categories, func(i, j int) bool {
			a, b := h.Categories[i], h.Categories[j]
			if a.Last != b.Last {
				return a.Last > b.Last
			}
			return a.Name < b.Name
		})
	}
	return h
}

// Recommended is the split for a salary: half for everyday spending and a
// fifth for fun, as in 50/30/20 with the wants kept smaller, and the rest
// put away. Until the savings cover a month most of that is the cushion's,
// with a little invested to keep the habit; after that it goes half and half.
func Recommended(savings float64, typicalMonth *float64) Split {
	if typicalMonth != nil && *typicalMonth > 0 && savings >= *typicalMonth {
		return Split{Everyday: 50, Savings: 15, Invest: 15, Fun: 20}
	}
	return Split{Everyday: 50, Savings: 25, Invest: 5, Fun: 20}
}

func planOf(in Input, typical *float64) PlanView {
	rec := Recommended(in.Plan.Savings, typical)
	p := PlanView{Savings: in.Plan.Savings, Investments: in.Plan.Investments, Split: rec, Recommended: rec}
	if in.Plan.Split != nil {
		p.Split, p.Custom = *in.Plan.Split, true
	}
	if typical != nil && *typical > 0 {
		v := in.Plan.Savings / *typical
		p.CushionMonths = &v
	}
	for i := len(in.Incomes) - 1; i >= 0; i-- {
		s := in.Incomes[i]
		if s.Kind != "salary" || s.Day.After(in.Today) {
			continue
		}
		key := "salary:" + s.ID
		if days(s.Day, in.Today)-1 <= salaryShownFor && !in.Dismissed[key] {
			part := func(pct int) float64 { return math.Round(s.Amount * float64(pct) / 100) }
			v := &Salary{IncomeID: s.ID, Date: day(s.Day), Description: s.Description, Amount: s.Amount, Key: key,
				Savings: part(p.Split.Savings), Invest: part(p.Split.Invest), Fun: part(p.Split.Fun)}
			v.Everyday = s.Amount - v.Savings - v.Invest - v.Fun
			p.Salary = v
		}
		break
	}
	return p
}

// tripsOf is each trip as it stands, and the expenses that are in any.
func tripsOf(in Input) ([]TripView, map[string]bool) {
	views, inAny := []TripView{}, map[string]bool{}
	for _, t := range in.Trips {
		v := TripView{ID: t.ID, Name: t.Name, Start: day(t.Start), End: day(t.End), Budget: t.Budget, Expenses: []TripExpense{}}
		for _, e := range in.Expenses {
			set, has := t.Override[e.ID]
			within := !e.Day.Before(t.Start) && !e.Day.After(t.End)
			if !has && (!within || e.Rule) {
				continue
			}
			included := !has || set
			if included {
				v.Spent += e.Amount
				inAny[e.ID] = true
			} else if !within {
				continue
			}
			v.Expenses = append(v.Expenses, TripExpense{ID: e.ID, Date: day(e.Day), Description: e.Description, Amount: e.Amount, Included: included})
		}
		v.Left = t.Budget - v.Spent
		switch {
		case in.Today.Before(t.Start):
			v.State = "ahead"
			v.LeftDay = math.Max(0, v.Left) / float64(days(t.Start, t.End))
		case in.Today.After(t.End):
			v.State = "over"
			v.PerDay = v.Spent / float64(days(t.Start, t.End))
		default:
			v.State = "on"
			v.PerDay = v.Spent / float64(days(t.Start, in.Today))
			v.LeftDay = math.Max(0, v.Left) / float64(days(in.Today, t.End))
		}
		views = append(views, v)
	}
	return views, inAny
}

// peopleOf is who owes what, the most first, less the reminders dismissed.
// A new share brings a person back.
func peopleOf(in Input) []Person {
	by := map[string]*Person{}
	newest := map[string]time.Time{}
	var names []string
	for _, o := range in.Owed {
		id := strings.ToLower(strings.Join(strings.Fields(o.Name), " "))
		p := by[id]
		if p == nil {
			p = &Person{Name: strings.TrimSpace(o.Name), Since: day(o.Day)}
			by[id] = p
			names = append(names, id)
		}
		p.Total += o.Amount
		p.Items = append(p.Items, OwedShare{ExpenseID: o.ExpenseID, Date: day(o.Day), Description: o.Description, Amount: o.Amount})
		if o.Day.After(newest[id]) {
			newest[id] = o.Day
		}
	}
	out := []Person{}
	for _, id := range names {
		p := by[id]
		p.Key = "owed:" + id + ":" + day(newest[id])
		if !in.Dismissed[p.Key] {
			out = append(out, *p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Total > out[j].Total })
	return out
}

// series is money by day.
type series map[time.Time]float64

func (s series) add(d time.Time, v float64) { s[d] += v }
func (s series) on(d time.Time) float64     { return s[d] }
func (s series) between(from, to time.Time) float64 {
	sum := 0.0
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		sum += s[d]
	}
	return sum
}

func quantile(v []float64, p float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64{}, v...)
	sort.Float64s(s)
	at := p * float64(len(s)-1)
	i := int(at)
	if i+1 >= len(s) {
		return s[len(s)-1]
	}
	return s[i] + (s[i+1]-s[i])*(at-float64(i))
}

// days counts both ends of from through to.
func days(from, to time.Time) int { return int(to.Sub(from).Hours()/24) + 1 }

func weekStart(d time.Time, start time.Weekday) time.Time {
	return d.AddDate(0, 0, -((int(d.Weekday()) - int(start) + 7) % 7))
}

func sameMonth(a, b time.Time) bool { return a.Year() == b.Year() && a.Month() == b.Month() }

func day(t time.Time) string { return t.Format(time.DateOnly) }
