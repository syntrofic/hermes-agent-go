package config

import (
	_ "embed"
	"encoding/json"
	"strconv"
	"sync"
)

//go:embed optional_env_vars.json
var optionalEnvJSON []byte

//go:embed env_vars_by_version.json
var envByVersionJSON []byte

// EnvVar is one OPTIONAL_ENV_VARS entry (insertion order preserved).
type EnvVar struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Advanced    bool     `json:"advanced"`
	Required    bool     `json:"is_required"`
	Tools       []string `json:"tools,omitempty"`
}

var (
	envOnce      sync.Once
	optionalVars []EnvVar
	optionalBy   map[string]EnvVar
	varsByVer    map[int][]string
)

func loadEnvTables() {
	envOnce.Do(func() {
		if err := json.Unmarshal(optionalEnvJSON, &optionalVars); err != nil {
			panic(err)
		}
		optionalBy = make(map[string]EnvVar, len(optionalVars))
		for _, ev := range optionalVars {
			optionalBy[ev.Name] = ev
		}
		raw := map[string][]string{}
		if err := json.Unmarshal(envByVersionJSON, &raw); err != nil {
			panic(err)
		}
		varsByVer = map[int][]string{}
		for k, v := range raw {
			n, err := strconv.Atoi(k)
			if err != nil {
				continue
			}
			varsByVer[n] = v
		}
	})
}

// OptionalEnvVars is OPTIONAL_ENV_VARS in definition order.
func OptionalEnvVars() []EnvVar {
	loadEnvTables()
	return optionalVars
}

// LookupOptionalEnv returns the catalog entry for name, if any.
func LookupOptionalEnv(name string) (EnvVar, bool) {
	loadEnvTables()
	ev, ok := optionalBy[name]
	return ev, ok
}

func toolsSuffix(tools []string, fmtStr string) string {
	if len(tools) == 0 {
		return ""
	}
	n := len(tools)
	if n > 2 {
		n = 2
	}
	joined := tools[0]
	for i := 1; i < n; i++ {
		joined += ", " + tools[i]
	}
	return sprintfOne(fmtStr, joined)
}

func sprintfOne(fmtStr, val string) string {
	for i := 0; i < len(fmtStr)-1; i++ {
		if fmtStr[i] == '{' && fmtStr[i+1] == '}' {
			return fmtStr[:i] + val + fmtStr[i+2:]
		}
		if fmtStr[i] == '%' && fmtStr[i+1] == 's' {
			return fmtStr[:i] + val + fmtStr[i+2:]
		}
	}
	return fmtStr + val
}
