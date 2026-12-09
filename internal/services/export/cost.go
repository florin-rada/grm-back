package export

import (
	"encoding/csv"
	"strconv"

	"github.com/florin-rada/grm-back/internal/services/cost"
)

// CostCSVHeader is the header row of the cost report CSV.
var CostCSVHeader = []string{"group_key", "group_id", "label", "currency", "amount", "job_count", "duration_seconds", "unpriced_jobs"}

// WriteCostCSV writes the header and one row per (group, currency) of rep. A
// group without priced costs gets one row with an empty currency and amount.
// The caller flushes w.
func WriteCostCSV(w *csv.Writer, rep cost.CostReport) error {
	if err := w.Write(CostCSVHeader); err != nil {
		return err
	}
	for _, g := range rep.Groups {
		id := ""
		if g.ID != 0 {
			id = strconv.FormatUint(g.ID, 10)
		}
		tail := []string{
			strconv.FormatInt(g.JobCount, 10),
			strconv.FormatFloat(g.DurationSeconds, 'f', -1, 64),
			strconv.FormatInt(g.UnpricedJobs, 10),
		}
		emit := func(currency, amount string) error {
			return w.Write([]string{SafeCell(g.Key), id, SafeCell(g.Label), SafeCell(currency), amount, tail[0], tail[1], tail[2]})
		}
		if len(g.Costs) == 0 {
			if err := emit("", ""); err != nil {
				return err
			}
			continue
		}
		for _, m := range g.Costs {
			if err := emit(m.Currency, m.Amount.StringFixed(2)); err != nil {
				return err
			}
		}
	}
	return w.Error()
}
