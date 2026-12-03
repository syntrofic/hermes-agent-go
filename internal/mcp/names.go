package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

const (
	ToolNamePrefix     = "mcp__"
	toolNameMaxLength  = 64
	toolNameHashLength = 8
)

var nonNameChars = regexp.MustCompile(`[^A-Za-z0-9_]`)

// SanitizeNameComponent is official sanitize_mcp_name_component.
func SanitizeNameComponent(value string) string {
	return nonNameChars.ReplaceAllString(value, "_")
}

// PrefixedToolName is official mcp_prefixed_tool_name (64-char clamp + sha256 suffix).
func PrefixedToolName(serverName, toolName string) string {
	full := ToolNamePrefix + SanitizeNameComponent(serverName) + "__" + SanitizeNameComponent(toolName)
	if len(full) <= toolNameMaxLength {
		return full
	}
	sum := sha256.Sum256([]byte(full))
	suffix := "_" + hex.EncodeToString(sum[:])[:toolNameHashLength]
	keep := toolNameMaxLength - len(suffix)
	if keep < 0 {
		keep = 0
	}
	return full[:keep] + suffix
}

// NotConnectedError is official typography when a named server has no live session.
func NotConnectedError(serverName string) string {
	return fmt.Sprintf("MCP server '%s' is not connected", serverName)
}

// MissingParamError is official typography for a required utility-tool argument.
func MissingParamError(param string) string {
	return fmt.Sprintf("Missing required parameter '%s'", param)
}

func MissingExecutableError(missing string) string {
	msg := fmt.Sprintf("missing executable '%s'", missing)
	base := missing
	if i := strings.LastIndexAny(missing, `/\`); i >= 0 {
		base = missing[i+1:]
	}
	switch base {
	case "npx", "npm", "node":
		msg += " (ensure Node.js is installed and PATH includes its bin directory, " +
			"or set mcp_servers.<name>.command to an absolute path and include " +
			"that directory in mcp_servers.<name>.env.PATH)"
	}
	return msg
}
