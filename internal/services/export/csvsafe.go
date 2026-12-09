// Package export streams jobs and the cost report as CSV or JSON.
package export

// SafeCell neutralizes spreadsheet formula injection: a cell starting with
// =, +, -, @, tab or carriage return is prefixed with a single quote.
func SafeCell(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	}
	return s
}
