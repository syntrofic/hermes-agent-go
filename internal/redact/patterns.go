package redact

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
)

//go:embed data/patterns.json
var patternsJSON []byte

type dumped struct {
	Re    *string  `json:"re"`
	Flags int      `json:"flags"`
	Set   []string `json:"set"`
	Tuple []string `json:"tuple"`
	Str   *string  `json:"str"`
}

var (
	tables     map[string]map[string]dumped
	tablesOnce sync.Once
)

// loadTables runs lazily: package-level pattern vars are initialised before init().
func loadTables() {
	tablesOnce.Do(func() {
		if err := json.Unmarshal(patternsJSON, &tables); err != nil {
			panic(err)
		}
	})
}

func entry(mod, name string) dumped {
	loadTables()
	d, ok := tables[mod][name]
	if !ok {
		panic(fmt.Sprintf("redact: %s.%s not dumped", mod, name))
	}
	return d
}

// pat compiles a dumped module-level pattern.
func pat(mod, name string) *Re {
	d := entry(mod, name)
	if d.Re == nil {
		panic(fmt.Sprintf("redact: %s.%s is not a pattern", mod, name))
	}
	return MustCompile(*d.Re, d.Flags)
}

// patSrc returns a dumped pattern's Python source and flags.
func patSrc(mod, name string) (string, int) {
	d := entry(mod, name)
	return *d.Re, d.Flags
}

func strset(mod, name string) map[string]bool {
	d := entry(mod, name)
	m := map[string]bool{}
	for _, s := range append(d.Set, d.Tuple...) {
		m[s] = true
	}
	return m
}

func strtuple(mod, name string) []string { return entry(mod, name).Tuple }

func strconst(mod, name string) string { return *entry(mod, name).Str }

func allPatterns() []string {
	loadTables()
	var out []string
	for m, v := range tables {
		for k, d := range v {
			if d.Re != nil {
				out = append(out, m+"|"+k)
			}
		}
	}
	sort.Strings(out)
	return out
}
