package vault

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

var LoginAutofillTokens = []string{"username", "email", "tel", "current-password"}
var PaymentAutofillTokens = []string{"cc-number", "cc-name", "cc-exp", "cc-exp-month", "cc-exp-year", "cc-csc"}
var AddressAutofillTokens = []string{"address-line1", "address-line2", "address-level2", "address-level1", "postal-code", "country-name", "country"}

var paymentFieldTokens = map[string]string{
	"card_number": "cc-number", "cardholder_name": "cc-name", "exp_month": "cc-exp-month",
	"exp_year": "cc-exp-year", "cvc": "cc-csc", "billing_postal_code": "postal-code",
}
var addressFieldTokens = map[string]string{
	"address_line1": "address-line1", "address_line2": "address-line2", "city": "address-level2",
	"state": "address-level1", "postal_code": "postal-code", "country": "country-name",
}

var (
	excludedPasswordRE = regexp.MustCompile(`\b(?:new|confirm|create|repeat)\s*password\b`)
	emailRE            = regexp.MustCompile(`\b(?:e[\s-]?mail|email address)\b`)
	telRE              = regexp.MustCompile(`\b(?:phone|telephone|mobile)\b`)
	usernameRE         = regexp.MustCompile(`\b(?:user\s*name|username|login|account|member|membership|mileageplus)\b`)
	otpRE              = regexp.MustCompile(`\b(?:one[\s-]?time|verification|security|auth(?:entication|enticator)?|2fa|two[\s-]?factor|mfa|totp|otp|passcode|sms)\b.*\b(?:code|pin|token)\b|\b(?:otp|totp|2fa|mfa|verification\s*code|passcode)\b`)
	checkoutHeuristics = []struct {
		re    *regexp.Regexp
		token string
	}{
		{regexp.MustCompile(`\b(?:card\s*number|cardnumber|ccnumber|cc\s*num|pan)\b`), "cc-number"},
		{regexp.MustCompile(`\b(?:name\s*on\s*card|cardholder|cc\s*name|ccname)\b`), "cc-name"},
		{regexp.MustCompile(`\b(?:cvc|cvv|csc|security\s*code|card\s*code)\b`), "cc-csc"},
		{regexp.MustCompile(`\b(?:exp(?:iry|iration)?\s*month|exp\s*mm|ccmonth)\b`), "cc-exp-month"},
		{regexp.MustCompile(`\b(?:exp(?:iry|iration)?\s*year|exp\s*yy(?:yy)?|ccyear)\b`), "cc-exp-year"},
		{regexp.MustCompile(`\b(?:exp(?:iry|iration)?(?:\s*date)?|mm\s*yy|valid\s*thru)\b`), "cc-exp"},
		{regexp.MustCompile(`\b(?:address\s*(?:line\s*)?2|apt|suite|unit)\b`), "address-line2"},
		{regexp.MustCompile(`\b(?:address(?:\s*line\s*1)?|street)\b`), "address-line1"},
		{regexp.MustCompile(`\b(?:city|town|locality)\b`), "address-level2"},
		{regexp.MustCompile(`\b(?:state|province|region|county)\b`), "address-level1"},
		{regexp.MustCompile(`\b(?:zip|postal|postcode)\b`), "postal-code"},
		{regexp.MustCompile(`\b(?:country)\b`), "country-name"},
	}
)

type LoginControl struct {
	Autocomplete string
	FormIndex    *int
	Index        int
	Label        string
	Name         string
	Type         string
	MaxLength    *int
}

func LoginControlFromMap(raw map[string]any) (LoginControl, bool) {
	out := LoginControl{
		Autocomplete: strMapValue(raw["autocomplete"]),
		Index:        intValue(raw["index"]),
		Label:        strMapValue(raw["label"]),
		Name:         strMapValue(raw["name"]),
		Type:         strMapValue(raw["type"]),
	}
	if value, ok := raw["formIndex"]; ok {
		if n, ok := pythonInteger(value); ok {
			out.FormIndex = &n
		}
	} else if value, ok := raw["form_index"]; ok {
		if n, ok := pythonInteger(value); ok {
			out.FormIndex = &n
		}
	}
	if value, ok := raw["maxLength"]; ok {
		if n, ok := pythonInteger(value); ok {
			out.MaxLength = &n
		}
	} else if value, ok := raw["max_length"]; ok {
		if n, ok := pythonInteger(value); ok {
			out.MaxLength = &n
		}
	}
	return out, true
}

func strMapValue(value any) string {
	text, _ := value.(string)
	return text
}

func intValue(value any) int {
	n, _ := pythonInteger(value)
	return n
}

func pythonInteger(value any) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		if float64(int(v)) == v {
			return int(v), true
		}
	case json.Number:
		n, err := strconv.Atoi(v.String())
		return n, err == nil
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(v))
		return n, err == nil
	}
	return 0, false
}

type ClassifiedLoginControl struct {
	Control LoginControl
	Score   int
	Token   string
}

func normalizeClassifierText(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return ' '
	}, value))
}

func loginSearchable(control LoginControl) string {
	return normalizeClassifierText(control.Name + " " + control.Label)
}

// IsExcludedLoginControl reports the hard exclusions shared by every fallback.
func IsExcludedLoginControl(control LoginControl) bool {
	for _, token := range strings.Fields(strings.ToLower(control.Autocomplete)) {
		if token == "new-password" || token == "one-time-code" {
			return true
		}
	}
	return excludedPasswordRE.MatchString(loginSearchable(control))
}

func ClassifyLoginControl(control LoginControl) *ClassifiedLoginControl {
	tokens := strings.Fields(strings.ToLower(control.Autocomplete))
	for _, token := range tokens {
		if token == "new-password" || token == "one-time-code" {
			return nil
		}
	}
	for _, token := range LoginAutofillTokens {
		if containsString(tokens, token) {
			return &ClassifiedLoginControl{Control: control, Score: 100, Token: token}
		}
	}
	if IsExcludedLoginControl(control) {
		return nil
	}
	searchable := loginSearchable(control)
	switch {
	case control.Type == "password":
		return &ClassifiedLoginControl{Control: control, Score: 90, Token: "current-password"}
	case control.Type == "email":
		return &ClassifiedLoginControl{Control: control, Score: 85, Token: "email"}
	case control.Type == "tel":
		return &ClassifiedLoginControl{Control: control, Score: 85, Token: "tel"}
	case emailRE.MatchString(searchable):
		return &ClassifiedLoginControl{Control: control, Score: 75, Token: "email"}
	case telRE.MatchString(searchable):
		return &ClassifiedLoginControl{Control: control, Score: 75, Token: "tel"}
	case usernameRE.MatchString(searchable):
		return &ClassifiedLoginControl{Control: control, Score: 70, Token: "username"}
	}
	return nil
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func ClassifyOTPControls(controls []LoginControl) []ClassifiedLoginControl {
	out := []ClassifiedLoginControl{}
	for _, control := range controls {
		if containsString(strings.Fields(strings.ToLower(control.Autocomplete)), "one-time-code") {
			out = append(out, ClassifiedLoginControl{Control: control, Score: 100, Token: "one-time-code"})
			continue
		}
		if !oneOf(control.Type, "text", "tel", "number", "password", "") {
			continue
		}
		if otpRE.MatchString(loginSearchable(control)) {
			out = append(out, ClassifiedLoginControl{Control: control, Score: 70, Token: "one-time-code"})
		}
	}
	return out
}

func oneOf(value string, values ...string) bool {
	for _, candidate := range values {
		if value == candidate {
			return true
		}
	}
	return false
}

type VaultFill struct {
	Index int    `json:"index"`
	Token string `json:"token"`
	Value string `json:"value"`
}

func SelectPasswordFill(classified []ClassifiedLoginControl, password string) []VaultFill {
	best := -1
	for i, item := range classified {
		if item.Token != "current-password" {
			continue
		}
		if best < 0 || item.Score > classified[best].Score || item.Score == classified[best].Score && item.Control.Index < classified[best].Control.Index {
			best = i
		}
	}
	if best < 0 || password == "" {
		return nil
	}
	return []VaultFill{{Index: classified[best].Control.Index, Token: "current-password", Value: password}}
}

func ClassifyCheckoutControl(control LoginControl) *ClassifiedLoginControl {
	tokens := strings.Fields(strings.ToLower(control.Autocomplete))
	for _, token := range append(append([]string{}, PaymentAutofillTokens...), AddressAutofillTokens...) {
		if containsString(tokens, token) {
			if token == "country" {
				token = "country-name"
			}
			return &ClassifiedLoginControl{Control: control, Score: 100, Token: token}
		}
	}
	if control.Type == "password" || control.Type == "email" {
		return nil
	}
	searchable := loginSearchable(control)
	for _, heuristic := range checkoutHeuristics {
		if heuristic.re.MatchString(searchable) {
			return &ClassifiedLoginControl{Control: control, Score: 70, Token: heuristic.token}
		}
	}
	return nil
}

func SelectCheckoutFills(classified []ClassifiedLoginControl, secret map[string]string, fieldTokens map[string]string) []VaultFill {
	values := map[string]string{}
	for field, token := range fieldTokens {
		if value := secret[field]; value != "" {
			values[token] = value
		}
	}
	if month := values["cc-exp-month"]; month != "" {
		if year := values["cc-exp-year"]; year != "" {
			if len(month) < 2 {
				month = "0" + month
			}
			if len(year) >= 2 {
				year = year[len(year)-2:]
			}
			values["cc-exp"] = month + "/" + year
		}
	}
	keys := make([]string, 0, len(values))
	for token := range values {
		keys = append(keys, token)
	}
	sort.Strings(keys)
	out := []VaultFill{}
	for _, token := range keys {
		best := -1
		for i, item := range classified {
			if item.Token != token {
				continue
			}
			if best < 0 || item.Score > classified[best].Score || item.Score == classified[best].Score && item.Control.Index < classified[best].Control.Index {
				best = i
			}
		}
		if best >= 0 {
			out = append(out, VaultFill{Index: classified[best].Control.Index, Token: token, Value: values[token]})
		}
	}
	if len(values["cc-exp"]) > 0 {
		filtered := out[:0]
		for _, fill := range out {
			if fill.Token != "cc-exp-month" && fill.Token != "cc-exp-year" {
				filtered = append(filtered, fill)
			}
		}
		out = filtered
	}
	return out
}

// CheckoutFieldTokens returns the canonical WHATWG token mapping for one kind.
func CheckoutFieldTokens(kind string) map[string]string {
	if kind == "payment" {
		out := map[string]string{}
		for key, value := range paymentFieldTokens {
			out[key] = value
		}
		return out
	}
	out := map[string]string{}
	for key, value := range addressFieldTokens {
		out[key] = value
	}
	return out
}

func BuildOTPFills(controls []ClassifiedLoginControl, code string) []VaultFill {
	if len(controls) == 0 {
		return nil
	}
	best := controls[0]
	for _, control := range controls[1:] {
		if control.Score > best.Score {
			best = control
		}
	}
	boxes := []ClassifiedLoginControl{}
	for _, control := range controls {
		if control.Control.MaxLength != nil && *control.Control.MaxLength == 1 {
			boxes = append(boxes, control)
		}
	}
	sort.SliceStable(boxes, func(i, j int) bool { return boxes[i].Control.Index < boxes[j].Control.Index })
	if len(boxes) == len(code) && len(code) > 0 {
		sameForm := true
		for i := 1; i < len(boxes); i++ {
			if boxes[i].Control.Index-boxes[i-1].Control.Index != 1 || !sameFormIndex(boxes[i-1].Control, boxes[i].Control) {
				sameForm = false
				break
			}
		}
		if sameForm {
			out := make([]VaultFill, 0, len(code))
			for i, box := range boxes {
				out = append(out, VaultFill{Index: box.Control.Index, Token: "one-time-code", Value: string([]rune(code)[i])})
			}
			return out
		}
	}
	return []VaultFill{{Index: best.Control.Index, Token: "one-time-code", Value: code}}
}

func sameFormIndex(a, b LoginControl) bool {
	if a.FormIndex == nil || b.FormIndex == nil {
		return a.FormIndex == nil && b.FormIndex == nil
	}
	return *a.FormIndex == *b.FormIndex
}

func jsonQuote(value string) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func parseIntOrZero(value string) int {
	n, _ := strconv.Atoi(value)
	return n
}
