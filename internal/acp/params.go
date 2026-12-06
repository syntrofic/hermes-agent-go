package acp

import "encoding/json"

// emptyResult is official normalize_result(None) / empty BaseModel dump:
// a present JSON object {}, never omitted.
var emptyResult = json.RawMessage(`{}`)

// pydanticMissingURL is official agent-client-protocol 0.9.0 typography
// (pydantic 2.14 ValidationError.errors() url for type=missing).
const pydanticMissingURL = "https://errors.pydantic.dev/2.14/v/missing"

type pydanticError struct {
	Type  string `json:"type"`
	Loc   []any  `json:"loc"`
	Msg   string `json:"msg"`
	Input any    `json:"input"`
	URL   string `json:"url"`
}

func invalidParamsMissing(input any, fields ...string) *rpcError {
	if input == nil {
		input = map[string]any{}
	}
	errs := make([]pydanticError, 0, len(fields))
	for _, f := range fields {
		errs = append(errs, pydanticError{
			Type:  "missing",
			Loc:   []any{f},
			Msg:   "Field required",
			Input: input,
			URL:   pydanticMissingURL,
		})
	}
	return &rpcError{Code: -32602, Message: "Invalid params", Data: map[string]any{"errors": errs}}
}

func invalidParamsDetails(details string) *rpcError {
	return &rpcError{Code: -32602, Message: "Invalid params", Data: map[string]any{"details": details}}
}

func parseParamsObject(raw json.RawMessage) (map[string]any, *rpcError) {
	if len(raw) == 0 || string(raw) == "null" {
		return map[string]any{}, nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, invalidParamsMissing(map[string]any{})
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

func stringField(m map[string]any, key string) (value string, present, isString bool) {
	v, ok := m[key]
	if !ok {
		return "", false, false
	}
	s, ok := v.(string)
	if !ok {
		return "", true, false
	}
	return s, true, true
}

func missingFields(m map[string]any, fields ...string) []string {
	var miss []string
	for _, f := range fields {
		if _, ok := m[f]; !ok {
			miss = append(miss, f)
		}
	}
	return miss
}
