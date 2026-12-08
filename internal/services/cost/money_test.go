package cost_test

import (
	"encoding/json"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/services/cost"
)

func TestCostOf(t *testing.T) {
	got := cost.CostOf(90, decimal.RequireFromString("0.5"))
	require.True(t, got.Equal(decimal.RequireFromString("0.75")), got.String())

	// An exact half cent must round up, not fall just below it.
	b, err := json.Marshal(cost.Money{Currency: "USD", Amount: cost.CostOf(20, decimal.RequireFromString("0.015"))})
	require.NoError(t, err)
	require.JSONEq(t, `{"currency":"USD","amount":"0.01"}`, string(b))
}

func TestMoneyJSON_Rounding(t *testing.T) {
	b, err := json.Marshal(cost.Money{Currency: "USD", Amount: decimal.RequireFromString("1.005")})
	require.NoError(t, err)
	require.JSONEq(t, `{"currency":"USD","amount":"1.01"}`, string(b))
	b, err = json.Marshal(cost.Money{Currency: "EUR", Amount: decimal.Zero})
	require.NoError(t, err)
	require.JSONEq(t, `{"currency":"EUR","amount":"0.00"}`, string(b))
}

func TestMoneys_AddSortsAndMerges(t *testing.T) {
	var m cost.Moneys
	m.Add("USD", decimal.NewFromInt(1))
	m.Add("EUR", decimal.NewFromInt(2))
	m.Add("USD", decimal.NewFromInt(3))
	require.Len(t, m, 2)
	require.Equal(t, "EUR", m[0].Currency)
	require.True(t, m[1].Amount.Equal(decimal.NewFromInt(4)))
	b, _ := json.Marshal(cost.Moneys(nil))
	require.Equal(t, "[]", string(b))
}
