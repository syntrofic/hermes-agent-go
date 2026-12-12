package lsp

import (
	_ "embed"
	"encoding/json"
	"sync"
)

//go:embed registry_data.json
var registryJSON []byte

// Server is one built-in registry entry (CLI surface: id / extensions / description).
type Server struct {
	ID          string   `json:"id"`
	Extensions  []string `json:"extensions"`
	Description string   `json:"description"`
}

// Recipe is one INSTALL_RECIPES entry.
type Recipe struct {
	Strategy  string   `json:"strategy"`
	Pkg       string   `json:"pkg"`
	Bin       string   `json:"bin"`
	ExtraPkgs []string `json:"extra_pkgs"`
}

type registryFile struct {
	Servers       []Server          `json:"servers"`
	UntrustedSafe []string          `json:"untrusted_safe"`
	Aliases       map[string]string `json:"aliases"`
	Recipes       map[string]Recipe `json:"recipes"`
}

var (
	regOnce sync.Once
	regData registryFile
	safeSet map[string]bool
)

func loadReg() {
	regOnce.Do(func() {
		if err := json.Unmarshal(registryJSON, &regData); err != nil {
			panic("lsp: registry_data.json: " + err.Error())
		}
		safeSet = map[string]bool{}
		for _, id := range regData.UntrustedSafe {
			safeSet[id] = true
		}
		if regData.Aliases == nil {
			regData.Aliases = map[string]string{}
		}
		if regData.Recipes == nil {
			regData.Recipes = map[string]Recipe{}
		}
	})
}

// BuiltinServers is the official SERVERS list (order preserved).
func BuiltinServers() []Server {
	loadReg()
	return append([]Server(nil), regData.Servers...)
}

// UntrustedSafe reports whether server_id is in UNTRUSTED_SAFE_SERVERS.
func UntrustedSafe(serverID string) bool {
	loadReg()
	return safeSet[serverID]
}

// RecipePkgFor maps a registry server_id to its install-recipe key.
func RecipePkgFor(serverID string) string {
	loadReg()
	if a, ok := regData.Aliases[serverID]; ok {
		return a
	}
	return serverID
}

// LookupRecipe returns the install recipe for a package key.
func LookupRecipe(pkg string) (Recipe, bool) {
	loadReg()
	r, ok := regData.Recipes[pkg]
	return r, ok
}
