package billing

import (
	"fmt"
	"math/big"
	"strings"
)

// FormatMoney is official agent.billing_view.format_money (ungrouped):
// whole dollars → "$X"; otherwise exactly 2dp; nil → "—".
func FormatMoney(v *string) string {
	if v == nil {
		return "—"
	}
	s := strings.TrimSpace(*v)
	if s == "" {
		return "—"
	}
	r := new(big.Rat)
	if _, ok := r.SetString(s); !ok {
		return "—"
	}
	if r.IsInt() {
		return "$" + r.Num().String()
	}
	f, _ := r.Float64()
	return fmt.Sprintf("$%.2f", f)
}

// WireStr is official _wire_str: Decimal/number → wire string (nil stays nil).
func WireStr(v *string) any {
	if v == nil {
		return nil
	}
	return *v
}

func strPtr(s string) *string { return &s }
