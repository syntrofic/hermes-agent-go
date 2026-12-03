// Package argparse is a port of the parts of Python's argparse (3.14) that the
// hermes CLI relies on: help/usage formatting, error messages and parsing.
// The parser tree is data-driven (see cli_spec.json, dumped from the live
// upstream parser by scripts/dump_argparse.py).
package argparse

import (
	"encoding/json"
	"fmt"
)

// SuppressStr is argparse.SUPPRESS.
const SuppressStr = "==SUPPRESS=="

// Text is an optional string that may also be SUPPRESS (Python: None | str | SUPPRESS).
type Text struct {
	Set      bool // false => None
	Suppress bool
	S        string
}

func (t *Text) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*t = Text{}
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		if s == SuppressStr {
			*t = Text{Set: true, Suppress: true}
			return nil
		}
		*t = Text{Set: true, S: s}
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err == nil && m["__suppress__"] != nil {
		*t = Text{Set: true, Suppress: true}
		return nil
	}
	return fmt.Errorf("argparse: bad text %s", b)
}

// Nargs mirrors argparse's nargs: None, int, '?', '*', '+', 'A...', '...', SUPPRESS.
type Nargs struct {
	Kind string // "none", "int", "?", "*", "+", "parser", "remainder", "suppress"
	N    int
}

func (n *Nargs) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*n = Nargs{Kind: "none"}
		return nil
	}
	var i int
	if err := json.Unmarshal(b, &i); err == nil {
		*n = Nargs{Kind: "int", N: i}
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	switch s {
	case "?", "*", "+":
		*n = Nargs{Kind: s}
	case "A...":
		*n = Nargs{Kind: "parser"}
	case "...":
		*n = Nargs{Kind: "remainder"}
	case SuppressStr:
		*n = Nargs{Kind: "suppress"}
	default:
		return fmt.Errorf("argparse: bad nargs %q", s)
	}
	return nil
}

type ChoiceHelp struct {
	Name    string `json:"name"`
	Help    Text   `json:"help"`
	Metavar Text   `json:"metavar"`
}

// Action is one argparse action.
type Action struct {
	Kind          string   `json:"kind"`
	OptionStrings []string `json:"option_strings"`
	Dest          string   `json:"dest"`
	Nargs         Nargs    `json:"nargs"`
	Const         any      `json:"const"`
	Default       any      `json:"default"`
	Type          *string  `json:"type"`
	Choices       []string `json:"choices"`
	Required      bool     `json:"required"`
	Help          Text     `json:"help"`
	Metavar       Text     `json:"metavar"`

	// subparsers action
	Title       *string      `json:"title"`
	ChoicesHelp []ChoiceHelp `json:"choices_help"`
	MapOrder    []string     `json:"parser_map_order"`
	Children    []*Parser    `json:"children"`

	parserMap map[string]*Parser
}

type Group struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
	Actions     []int   `json:"actions"`
}

type MutexGroup struct {
	Required bool  `json:"required"`
	Actions  []int `json:"actions"`
}

// Parser is an argparse.ArgumentParser.
type Parser struct {
	Name           string         `json:"name"`
	Aliases        []string       `json:"aliases"`
	Prog           string         `json:"prog"`
	Description    *string        `json:"description"`
	Epilog         *string        `json:"epilog"`
	Usage          *string        `json:"usage"`
	AddHelp        bool           `json:"add_help"`
	FormatterClass string         `json:"formatter_class"`
	PrefixChars    string         `json:"prefix_chars"`
	AllowAbbrev    bool           `json:"allow_abbrev"`
	ParserClass    string         `json:"parser_class"`
	Actions        []*Action      `json:"actions"`
	Groups         []Group        `json:"groups"`
	Mutex          []MutexGroup   `json:"mutex"`
	Defaults       map[string]any `json:"defaults"`
	JSONVerb       *string        `json:"json_verb"`

	optionActions map[string]*Action
	optionOrder   []string
}

// LoadSpec decodes a cli_spec.json and links the tree.
func LoadSpec(data []byte) (*Parser, error) {
	var p Parser
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, err
	}
	p.link()
	return &p, nil
}

func (p *Parser) link() {
	p.optionActions = map[string]*Action{}
	p.optionOrder = nil
	for _, a := range p.Actions {
		for _, o := range a.OptionStrings {
			p.optionActions[o] = a
			p.optionOrder = append(p.optionOrder, o)
		}
		if a.Kind == "_SubParsersAction" {
			a.parserMap = map[string]*Parser{}
			a.Choices = a.MapOrder
			for _, c := range a.Children {
				c.link()
				a.parserMap[c.Name] = c
				for _, al := range c.Aliases {
					a.parserMap[al] = c
				}
			}
		}
	}
}

func (a *Action) isSubparsers() bool { return a.Kind == "_SubParsersAction" }

// Subparser returns the child parser registered under name (or alias).
func (a *Action) Subparser(name string) *Parser { return a.parserMap[name] }

func (p *Parser) positionals() []*Action {
	var out []*Action
	for _, a := range p.Actions {
		if len(a.OptionStrings) == 0 {
			out = append(out, a)
		}
	}
	return out
}
