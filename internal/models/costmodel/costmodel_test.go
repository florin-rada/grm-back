package costmodel

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func u(v uint64) *uint64 { return &v }
func s(v string) *string { return &v }

func valid(m CostModel) CostModel {
	if m.Rate.IsZero() {
		m.Rate = decimal.RequireFromString("1.5")
	}
	if m.Currency == "" {
		m.Currency = "USD"
	}
	return m
}

func TestCostModel_Validate(t *testing.T) {
	tests := []struct {
		name string
		m    CostModel
		ok   bool
	}{
		{"global valid", CostModel{Type: TypeGlobal}, true},
		{"global with team", CostModel{Type: TypeGlobal, TeamID: u(1)}, false},
		{"global with runner", CostModel{Type: TypeGlobal, RunnerID: u(1)}, false},
		{"global with tag", CostModel{Type: TypeGlobal, Tag: s("x")}, false},
		{"per_team valid", CostModel{Type: TypePerTeam, TeamID: u(1)}, true},
		{"per_team no team", CostModel{Type: TypePerTeam}, false},
		{"per_team with runner", CostModel{Type: TypePerTeam, TeamID: u(1), RunnerID: u(2)}, false},
		{"per_team with tag", CostModel{Type: TypePerTeam, TeamID: u(1), Tag: s("x")}, false},
		{"per_runner valid", CostModel{Type: TypePerRunner, TeamID: u(1), RunnerID: u(2)}, true},
		{"per_runner no runner", CostModel{Type: TypePerRunner, TeamID: u(1)}, false},
		{"per_runner no team", CostModel{Type: TypePerRunner, RunnerID: u(2)}, false},
		{"per_runner with tag", CostModel{Type: TypePerRunner, TeamID: u(1), RunnerID: u(2), Tag: s("x")}, false},
		{"per_tag valid", CostModel{Type: TypePerTag, TeamID: u(1), Tag: s("docker")}, true},
		{"per_tag max length", CostModel{Type: TypePerTag, TeamID: u(1), Tag: s(strings.Repeat("a", 255))}, true},
		{"per_tag too long", CostModel{Type: TypePerTag, TeamID: u(1), Tag: s(strings.Repeat("a", 256))}, false},
		{"per_tag empty tag", CostModel{Type: TypePerTag, TeamID: u(1), Tag: s("")}, false},
		{"per_tag no tag", CostModel{Type: TypePerTag, TeamID: u(1)}, false},
		{"per_tag no team", CostModel{Type: TypePerTag, Tag: s("x")}, false},
		{"per_tag with runner", CostModel{Type: TypePerTag, TeamID: u(1), Tag: s("x"), RunnerID: u(2)}, false},
		{"unknown type", CostModel{Type: "bogus"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := valid(tt.m).Validate()
			if tt.ok {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}

	t.Run("zero rate ok", func(t *testing.T) {
		m := CostModel{Type: TypeGlobal, Rate: decimal.Zero, Currency: "USD"}
		require.NoError(t, m.Validate())
	})
	t.Run("negative rate", func(t *testing.T) {
		m := CostModel{Type: TypeGlobal, Rate: decimal.NewFromInt(-1), Currency: "USD"}
		require.Error(t, m.Validate())
	})
	for _, c := range []string{"usd", "US", "USDX", "", "U1D"} {
		t.Run("currency "+c, func(t *testing.T) {
			m := CostModel{Type: TypeGlobal, Rate: decimal.NewFromInt(1), Currency: c}
			require.Error(t, m.Validate())
		})
	}
}

func TestCostModel_ComputeScopeKey(t *testing.T) {
	require.Equal(t, "global:::", CostModel{Type: TypeGlobal}.ComputeScopeKey())
	require.Equal(t, "per_team:5::", CostModel{Type: TypePerTeam, TeamID: u(5)}.ComputeScopeKey())
	require.Equal(t, "per_runner:5:9:", CostModel{Type: TypePerRunner, TeamID: u(5), RunnerID: u(9)}.ComputeScopeKey())
	require.Equal(t, "per_tag:5::docker", CostModel{Type: TypePerTag, TeamID: u(5), Tag: s("docker")}.ComputeScopeKey())
}

func TestCostModel_BeforeSaveSetsScopeKey(t *testing.T) {
	m := CostModel{Type: TypePerTeam, TeamID: u(5)}
	require.NoError(t, m.BeforeSave(nil))
	require.Equal(t, "per_team:5::", m.ScopeKey)
}

func TestCostModel_JSON(t *testing.T) {
	m := CostModel{ID: 1, Type: TypeGlobal, Rate: decimal.RequireFromString("0.250000"), Currency: "EUR", CreatedBy: 3, ScopeKey: "global:::"}
	b, err := json.Marshal(m)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(b, &got))
	require.Equal(t, "0.25", got["rate"])
	require.Equal(t, "global", got["type"])
	require.EqualValues(t, 3, got["created_by"])
	require.NotContains(t, got, "scope_key")
}

func TestCostModel_Validate_RatePrecision(t *testing.T) {
	ok := CostModel{Type: TypeGlobal, Currency: "USD", Rate: decimal.RequireFromString("0.123456")}
	if err := ok.Validate(); err != nil {
		t.Fatalf("6 decimals rejected: %v", err)
	}
	for _, r := range []string{"0.1234567", "1000000000000", "1e10000", "1e-10000"} {
		m := CostModel{Type: TypeGlobal, Currency: "USD", Rate: decimal.RequireFromString(r)}
		if m.Validate() == nil {
			t.Errorf("rate %s accepted", r)
		}
	}
}

func TestCostModel_Validate_HugeExponentRejectedFast(t *testing.T) {
	ok := CostModel{Type: TypeGlobal, Currency: "USD", Rate: decimal.RequireFromString("10.000000000")}
	if err := ok.Validate(); err != nil {
		t.Fatalf("trailing zeros rejected: %v", err)
	}
	// Parsing caps exponents at +/-10000; decimal.New reaches values a
	// future parser or another code path could still produce.
	for _, r := range []decimal.Decimal{decimal.New(1, 10000), decimal.New(1, -10000), decimal.New(1, 1000000000), decimal.New(1, -1000000000)} {
		m := CostModel{Type: TypeGlobal, Currency: "USD", Rate: r}
		err := m.Validate()
		if err == nil || !strings.Contains(err.Error(), "rate is out of range") {
			t.Errorf("rate 1e%d: got %v, want out of range", r.Exponent(), err)
		}
	}
}
