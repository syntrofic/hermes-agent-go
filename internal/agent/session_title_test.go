package agent

import (
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"testing"
)

func TestGeneratedTitle(t *testing.T) {
	for _, tc := range [][3]string{
		{`{"title":"Résoudre lâ€™erreur"}`, "", "Résoudre l’erreur"},
		{"```json\n{\"title\":\"Fix checkout bug!\"}\n```", "", "Fix checkout bug"},
		{"", "", ""},
		{"", "arbitrary text", ""},
		{"", `{"title":"Structured reply"}`, "Structured reply"},
		{"```json\n{\"title\":\"cut", "", ""},
		{"Title: 'Ship package'\nextra", "", "Ship package"},
		{"【Postgres connection pool exhaustion】", "", ""},
		{"这是一句很长的回答，它的长度远远超过了我们需要的简短标题。", "", ""},
		{"Word count far exceeds what a useful short generated title would ever look like", "", ""},
	} {
		if got := generatedTitle(chatcompletions.Result{Content: tc[0], ReasoningContent: tc[1]}, "Résoudre l’erreur"); got != tc[2] {
			t.Errorf("title got %q want %q", got, tc[2])
		}
	}
	if titleSnippet("<command-name>/x</command-name>  問題") != "問題" || titleSnippet("@file:\"a b\"") != "" {
		t.Fatal("title opener guard")
	}
}
