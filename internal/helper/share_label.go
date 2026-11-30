package helper

import (
	"fmt"
	"strings"

	"github.com/shopspring/decimal"
)

// ShareLabel names a share on an expense (#35) in a refusal: "Sam's ₱1,500",
// in the expense's currency.
func ShareLabel(name string, amount decimal.Decimal, currency string) string {
	return fmt.Sprintf("%s's %s", name, money(amount, currency))
}

func money(amount decimal.Decimal, currency string) string {
	symbol := map[string]string{"PHP": "₱", "USD": "$", "EUR": "€", "JPY": "¥"}[currency]
	value := amount.StringFixed(2)
	if strings.HasSuffix(value, ".00") {
		value = strings.TrimSuffix(value, ".00")
	}
	whole, frac, _ := strings.Cut(value, ".")
	var grouped strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			grouped.WriteByte(',')
		}
		grouped.WriteRune(r)
	}
	value = grouped.String()
	if frac != "" {
		value += "." + frac
	}
	if symbol == "" {
		return currency + " " + value
	}
	return symbol + value
}
