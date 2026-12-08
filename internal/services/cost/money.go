package cost

import (
	"encoding/json"
	"sort"

	"github.com/shopspring/decimal"
)

// Money is an amount in one currency. It marshals with the amount as a string
// of two decimals, rounded half-up; nothing else is rounded.
type Money struct {
	Currency string
	Amount   decimal.Decimal
}

// MarshalJSON implements json.Marshaler.
func (m Money) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Currency string `json:"currency"`
		Amount   string `json:"amount"`
	}{m.Currency, m.Amount.Round(2).StringFixed(2)})
}

// Moneys holds one Money per currency, sorted by currency. Mixed currencies
// are never summed together.
type Moneys []Money

// MarshalJSON renders nil as [].
func (m Moneys) MarshalJSON() ([]byte, error) {
	if m == nil {
		return []byte("[]"), nil
	}
	return json.Marshal([]Money(m))
}

// Add adds amount to the entry of currency, inserting it in sorted position.
func (m *Moneys) Add(currency string, amount decimal.Decimal) {
	i := sort.Search(len(*m), func(i int) bool { return (*m)[i].Currency >= currency })
	if i < len(*m) && (*m)[i].Currency == currency {
		(*m)[i].Amount = (*m)[i].Amount.Add(amount)
		return
	}
	*m = append(*m, Money{})
	copy((*m)[i+1:], (*m)[i:])
	(*m)[i] = Money{Currency: currency, Amount: amount}
}

// CostOf prices durationSeconds at rate per minute.
func CostOf(durationSeconds float64, rate decimal.Decimal) decimal.Decimal {
	return costOfDec(decimal.NewFromFloat(durationSeconds), rate)
}

func costOfDec(seconds, rate decimal.Decimal) decimal.Decimal {
	// Multiply first: seconds×rate is exact, and dividing last keeps an
	// exact half cent (20 s at 0.015/min = 0.005) from landing just below it.
	return seconds.Mul(rate).Div(decimal.NewFromInt(60))
}
