package outlook

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Nudge is something worth doing or knowing now. Its key names the one
// occasion: the owner is told about it once, and dismissing it lasts until
// there is another.
type Nudge struct {
	Key   string `json:"key"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Body  string `json:"body"`
	// Urgent is money gone wrong, not just worth a look.
	Urgent bool `json:"urgent"`
	// TripID is the trip it is about, if one.
	TripID string `json:"trip_id,omitempty"`
}

// nudgesOf is what to tell the owner, the most pressing first.
func nudgesOf(in Input, o Outlook, ordinary series, first time.Time) []Nudge {
	out := []Nudge{}
	add := func(n Nudge) {
		if !in.Dismissed[n.Key] {
			out = append(out, n)
		}
	}
	month, week := in.Today.Format("2006-01"), day(weekStart(in.Today, in.WeekStart))

	if o.Money.OnHand != 0 && o.Money.Spendable < 0 {
		add(Nudge{Key: "negative:" + month, Kind: "negative", Urgent: true, Title: "Your spendable money is below zero",
			Body: fmt.Sprintf("You are %s into what you set aside. Hold off on anything that can wait, or move some back.", peso(-o.Money.Spendable))})
	} else if o.Money.LastsDays != nil && *o.Money.LastsDays < 14 {
		add(Nudge{Key: "low:" + week, Kind: "low", Urgent: true, Title: "Your money is running low",
			Body: fmt.Sprintf("%s lasts about %s at your usual pace.", peso(o.Money.Spendable), plural(*o.Money.LastsDays, "day"))})
	}

	for _, t := range o.Trips {
		end, _ := time.Parse(time.DateOnly, t.End)
		if t.State == "ahead" || (t.State == "over" && days(end, in.Today)-1 > tripShownFor) {
			continue
		}
		switch {
		case t.Left < 0:
			add(Nudge{Key: "trip-over:" + t.ID, Kind: "trip_over", Urgent: true, TripID: t.ID, Title: t.Name + " is over its budget",
				Body: fmt.Sprintf("%s spent of %s, so %s over. That is about %s a day.", peso(t.Spent), peso(t.Budget), peso(-t.Left), peso(t.PerDay))})
		case t.State == "on" && t.Spent >= 0.8*t.Budget:
			add(Nudge{Key: "trip-near:" + t.ID, Kind: "trip_near", TripID: t.ID, Title: t.Name + " is close to its budget",
				Body: fmt.Sprintf("%s left of %s, with %s to go.", peso(t.Left), peso(t.Budget), plural(days(in.Today, end), "day"))})
		}
	}

	if n, ok := fast(in, o, ordinary, first); ok {
		add(n)
	}

	if s := o.Plan.Salary; s != nil {
		body := fmt.Sprintf("Suggested: %s to savings, %s to invest, %s for fun and %s for everyday.", peso(s.Savings), peso(s.Invest), peso(s.Fun), peso(s.Everyday))
		add(Nudge{Key: s.Key, Kind: "salary", Title: peso(s.Amount) + " salary to share out", Body: body})
	}

	var people []string
	total, newest := 0.0, ""
	for _, p := range o.Owed {
		since, _ := time.Parse(time.DateOnly, p.Since)
		if days(since, in.Today)-1 < owedAfter {
			continue
		}
		people = append(people, p.Name)
		total += p.Total
		newest = max(newest, p.Key[strings.LastIndex(p.Key, ":")+1:])
	}
	if len(people) > 0 {
		title := people[0] + " owes you " + peso(total)
		body := "Send a reminder from Money."
		if len(people) > 1 {
			title = fmt.Sprintf("%d people owe you %s", len(people), peso(total))
			body = names(people) + ". Send each a reminder from Money."
		}
		add(Nudge{Key: "owed:" + newest, Kind: "owed", Title: title, Body: body})
	}
	return out
}

// fast is the last few days costing more than nine in ten such stretches
// have, and well over the owner's usual.
func fast(in Input, o Outlook, ordinary series, first time.Time) (Nudge, bool) {
	if o.Today.UsualDay == nil {
		return Nudge{}, false
	}
	from := in.Today.AddDate(0, 0, 1-fastDays)
	past := windows(ordinary, latest(first, in.Today.AddDate(0, 0, -historyDays)), from.AddDate(0, 0, -1), fastDays)
	if len(past) < minWindows {
		return Nudge{}, false
	}
	spent := ordinary.between(from, in.Today)
	if spent < quantile(past, 0.9) || spent < 1.5*fastDays**o.Today.UsualDay {
		return Nudge{}, false
	}
	// One a week, by the week of the last day with spending: a quiet Sunday
	// after a big Saturday is the same occasion.
	var each []string
	last := in.Today
	for d := from; !d.After(in.Today); d = d.AddDate(0, 0, 1) {
		each = append(each, d.Format("Mon")+" "+peso(ordinary.on(d)))
		if ordinary.on(d) > 0 {
			last = d
		}
	}
	return Nudge{Key: "fast:" + day(weekStart(last, in.WeekStart)), Kind: "fast", Title: fmt.Sprintf("%s spent in %d days", peso(spent), fastDays),
		Body: fmt.Sprintf("%s. That is about %s a day; your usual is %s.", strings.Join(each, ", "), peso(spent/fastDays), peso(*o.Today.UsualDay))}, true
}

func latest(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// names lists up to three, then how many more.
func names(s []string) string {
	switch n := len(s); {
	case n > 3:
		return fmt.Sprintf("%s and %d more", strings.Join(s[:2], ", "), n-2)
	case n > 1:
		return strings.Join(s[:n-1], ", ") + " and " + s[n-1]
	}
	return s[0]
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// peso is a whole amount: ₱3,900.
func peso(v float64) string {
	n := int64(math.Round(v))
	sign := ""
	if n < 0 {
		sign, n = "-", -n
	}
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return sign + "₱" + s
}

// round takes every amount to the centavo.
func round(o *Outlook) {
	c := func(vs ...*float64) {
		for _, v := range vs {
			if v != nil {
				*v = math.Round(*v*100) / 100
			}
		}
	}
	m, t, f := &o.Money, &o.Today, &o.Forecast
	c(&m.OnHand, &m.Savings, &m.Investments, &m.Bills, &m.Trips, &m.Spendable, &m.Free)
	c(&t.Budget, &t.Spent, &t.Left, t.UsualDay, &t.WeekBudget, &t.WeekSpent, &t.WeekLeft)
	c(&f.MonthSpent, &f.AllowanceWeek, o.Habits.TypicalMonth, o.Plan.CushionMonths)
	for _, r := range []*Range{f.Week, f.Month, f.Left} {
		if r != nil {
			c(&r.Low, &r.Mid, &r.High)
		}
	}
	for i := range o.Habits.Weekdays {
		c(&o.Habits.Weekdays[i])
	}
	for i := range o.Habits.Categories {
		c(&o.Habits.Categories[i].Last, &o.Habits.Categories[i].Usual)
	}
	for i := range o.Trips {
		v := &o.Trips[i]
		c(&v.Spent, &v.Left, &v.PerDay, &v.LeftDay)
	}
	for i := range o.Owed {
		c(&o.Owed[i].Total)
	}
}
