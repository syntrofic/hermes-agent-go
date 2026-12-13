package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestComputerApprovalUsesInteractiveEditor(t *testing.T) {
	for _, tc := range []struct {
		name     string
		answer   string
		answered bool
		choice   string
	}{
		{name: "approve", answer: "yes\n", answered: true, choice: "once"},
		{name: "session", answer: "s\n", answered: true, choice: "session"},
		{name: "always", answer: "a\n", answered: true, choice: "always"},
		{name: "default deny", answer: "\n", answered: true, choice: "deny"},
		{name: "explicit deny", answer: "no\n", answered: true, choice: "deny"},
		{name: "unknown denies", answer: "later\n", answered: true, choice: "deny"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			prompts := &vaultPrompts{c: &Ctx{Stdin: strings.NewReader(tc.answer), Stdout: &output}}
			choice, answered := prompts.approveComputerUse("cua:click:foreground", "Click Submit", "Allow this desktop action?")
			if answered != tc.answered || choice != tc.choice {
				t.Fatalf("decision = %q %v", choice, answered)
			}
			if !strings.Contains(output.String(), "Click Submit") || !strings.Contains(output.String(), "Allow this desktop action?") || !strings.Contains(output.String(), "[s]ession") {
				t.Fatalf("approval prompt = %q", output.String())
			}
		})
	}
}
