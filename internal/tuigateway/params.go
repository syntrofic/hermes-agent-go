package tuigateway

import (
	"fmt"
	"strings"
)

// StrParam is official methods_session._str_param: str(params[key]).strip()
// with default for missing / falsy values (Python `or`).
func StrParam(params map[string]any, key, def string) string {
	v, ok := params[key]
	if !ok || !PyTruthy(v) {
		return def
	}
	return strings.TrimSpace(fmt.Sprint(v))
}
