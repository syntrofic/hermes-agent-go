package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/personality"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// runResumedLoop holds the conversation lease only during the turn. The
// provider receives one current system prompt plus the active transcript.
// Only the new user prompt and the model/tool responses are written back.
func runResumedLoop(ctx context.Context, opts LoopOpts, id string, now time.Time, ephemeral string, turn *store.ResumeTurn, profileHome string) (LoopResult, error) {
	if turn == nil {
		if profileHome == "" {
			profileHome = home.Dir()
		}
		path := store.DefaultPath(profileHome)
		if !store.Exists(path) {
			return LoopResult{}, fmt.Errorf("session '%s' not found", id)
		}
		db, err := store.Open(path)
		if err != nil {
			return LoopResult{}, err
		}
		defer db.Close()
		turn, err = db.BeginResumeTurn(id)
		if err != nil {
			return LoopResult{}, err
		}
		defer turn.Release()
	}
	history, err := turn.History()
	if err != nil {
		return LoopResult{}, err
	}
	last := len(opts.Request.Messages) - 1
	if last > 0 && opts.Request.Messages[0].Role == "system" {
		prompt, err := turn.SystemPrompt(opts.Request.Messages[0].Content)
		if err != nil {
			return LoopResult{}, err
		}
		opts.Request.Messages[0].Content = personality.ApplyEphemeral(prompt, ephemeral)
	}
	messages := make([]chatcompletions.Message, 0, len(history)+last+1)
	messages = append(messages, opts.Request.Messages[:last]...)
	for _, row := range history {
		msg := chatcompletions.Message{Role: row.Role, Content: row.Content, ToolCallID: row.ToolCallID, Name: row.ToolName}
		if row.Role == "tool" && strings.TrimSpace(row.APIContent) != "" {
			content, summary, images, multimodal := chatcompletions.DecodeMultimodalToolResultParts(row.APIContent)
			if multimodal {
				if err := chatcompletions.ValidateInlineImages(images); err != nil {
					images = nil
				}
				msg.Content, msg.Images = content, images
				msg.ToolSummary = summary
			}
		}
		if row.ToolCalls != "" {
			if err = json.Unmarshal([]byte(row.ToolCalls), &msg.ToolCalls); err != nil {
				return LoopResult{}, fmt.Errorf("cannot replay stored tool calls: %w", err)
			}
		}
		messages = append(messages, msg)
	}
	offset := len(messages)
	opts.Request.Messages = append(messages, opts.Request.Messages[last])
	ctx, cancel := context.WithCancelCause(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := turn.Renew(); err != nil {
					cancel(err)
					return
				}
			}
		}
	}()
	defer func() { cancel(nil); <-done }()
	loop, err := RunLoop(ctx, opts)
	if ctx.Err() != nil {
		return loop, context.Cause(ctx)
	}
	if err != nil {
		return loop, err
	}
	rows := storedConversationRows(id, loop.Messages[offset:], now)
	replacedUser := false
	for i := range rows {
		if !replacedUser && rows[i].Role == "user" && rows[i].Content == opts.APIUserContent {
			rows[i].Content = opts.StoredUserContent
			if opts.APIUserContent != opts.StoredUserContent {
				rows[i].APIContent = opts.APIUserContent
			}
			replacedUser = true
		}
	}
	if err = turn.Append(rows, opts.Request.Model, loop.APICalls); err != nil {
		return loop, fmt.Errorf("persist resumed session: %w", err)
	}
	return loop, nil
}

func storedConversationRows(id string, messages []chatcompletions.Message, now time.Time) []store.Message {
	ts := float64(now.UnixNano()) / 1e9
	rows := make([]store.Message, 0, len(messages))
	for _, m := range messages {
		if m.Role == "system" {
			continue
		}
		row := store.Message{SessionID: id, Role: m.Role, Content: m.Content, Timestamp: ts + float64(len(rows))*0.001, ToolCallID: m.ToolCallID, ToolName: m.Name}
		if m.Role == "tool" && (len(m.Images) > 0 || m.ToolSummary != "") {
			if m.ToolSummary != "" {
				row.Content = m.ToolSummary
			}
			row.APIContent = chatcompletions.EncodeMultimodalToolResultParts(m.Content, row.Content, m.Images)
		}
		if len(m.ToolCalls) > 0 {
			if b, err := json.Marshal(m.ToolCalls); err == nil {
				row.ToolCalls = string(b)
			}
		}
		rows = append(rows, row)
	}
	return rows
}
