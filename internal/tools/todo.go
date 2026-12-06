package tools

import (
	"fmt"
	"strings"
)

const (
	maxTodoContentChars = 4000
	maxTodoItems        = 256
	todoTruncMarker     = "… [truncated]"
)

var validTodoStatuses = map[string]bool{
	"pending": true, "in_progress": true, "completed": true, "cancelled": true,
}

// TodoItem is one entry in the session todo list (official TodoStore item).
type TodoItem struct {
	ID      string `json:"id"`
	Content string `json:"content"`
	Status  string `json:"status"`
	Parent  string `json:"parent,omitempty"`
}

// TodoStore is the in-memory revisioned list (one per SessionState).
type TodoStore struct {
	items    []TodoItem
	revision int
}

func (s *SessionState) todos() *TodoStore {
	if s.Todos == nil {
		s.Todos = &TodoStore{}
	}
	return s.Todos
}

// TodoList is official todo_tool: omit todos → read; pass todos → write/merge.
func TodoList(args map[string]any, env Env) string {
	st := env.state()
	st.mu.Lock()
	defer st.mu.Unlock()
	store := st.todos()
	raw, has := args["todos"]
	if !has || raw == nil {
		return officialJSON(map[string]any{"todos": store.read(), "revision": store.revision})
	}
	list, ok := raw.([]any)
	if !ok {
		return officialJSON(map[string]any{"error": fmt.Sprintf("todos must be a list, got %s", pyTypeName(raw))})
	}
	merge := argBool(args, "merge", false)
	items, err := store.write(list, merge)
	if err != nil {
		return officialJSON(map[string]any{"error": err.Error()})
	}
	return officialJSON(map[string]any{"todos": items, "revision": store.revision})
}

func (t *TodoStore) read() []map[string]any {
	out := make([]map[string]any, 0, len(t.items))
	for _, it := range t.items {
		m := map[string]any{"id": it.ID, "content": it.Content, "status": it.Status}
		if it.Parent != "" {
			m["parent"] = it.Parent
		}
		out = append(out, m)
	}
	return out
}

func (t *TodoStore) write(todos []any, merge bool) ([]map[string]any, error) {
	before := append([]TodoItem(nil), t.items...)
	var err error
	if merge {
		err = t.merge(todos)
	} else {
		t.items, err = t.freshItems(todos)
	}
	if err != nil {
		t.items = before
		return nil, err
	}
	t.settle()
	if !todoEqual(before, t.items) {
		t.revision++
	}
	return t.read(), nil
}

func (t *TodoStore) settle() {
	if len(t.items) > maxTodoItems {
		t.items = t.items[:maxTodoItems]
	}
	t.sanitizeParents()
}

func (t *TodoStore) freshItems(todos []any) ([]TodoItem, error) {
	deduped := dedupeTodos(todos)
	out := make([]TodoItem, 0, len(deduped))
	for _, raw := range deduped {
		it, err := validateTodo(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return normalizeTodoOrder(out), nil
}

func (t *TodoStore) merge(todos []any) error {
	existing := map[string]TodoItem{}
	order := make([]string, 0, len(t.items))
	for _, it := range t.items {
		existing[it.ID] = it
		order = append(order, it.ID)
	}
	for _, raw := range dedupeTodos(todos) {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		id := strings.TrimSpace(argString(m, "id", ""))
		if id == "" {
			continue
		}
		cur, ok := existing[id]
		if !ok {
			it, err := validateTodo(raw)
			if err != nil {
				return err
			}
			existing[it.ID] = it
			order = append(order, it.ID)
			continue
		}
		if c := strings.TrimSpace(argString(m, "content", "")); c != "" {
			cur.Content = capTodoContent(c)
		}
		if st := strings.TrimSpace(strings.ToLower(argString(m, "status", ""))); validTodoStatuses[st] {
			cur.Status = st
		}
		if _, has := m["parent"]; has {
			parent := strings.TrimSpace(argString(m, "parent", ""))
			cur.Parent = parent
		}
		existing[id] = cur
	}
	rebuilt := make([]TodoItem, 0, len(order))
	seen := map[string]bool{}
	for _, id := range order {
		if seen[id] {
			continue
		}
		seen[id] = true
		rebuilt = append(rebuilt, existing[id])
	}
	t.items = normalizeTodoOrder(rebuilt)
	return nil
}

func (t *TodoStore) sanitizeParents() {
	ids := map[string]bool{}
	for _, it := range t.items {
		ids[it.ID] = true
	}
	for i := range t.items {
		if t.items[i].Parent != "" && !ids[t.items[i].Parent] {
			t.items[i].Parent = ""
		}
		if t.items[i].Parent == t.items[i].ID {
			t.items[i].Parent = ""
		}
	}
}

func validateTodo(raw any) (TodoItem, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return TodoItem{}, fmt.Errorf("todo item must be an object")
	}
	id := strings.TrimSpace(argString(m, "id", ""))
	content := strings.TrimSpace(argString(m, "content", ""))
	status := strings.TrimSpace(strings.ToLower(argString(m, "status", "pending")))
	if id == "" {
		return TodoItem{}, fmt.Errorf("todo item requires a non-empty id")
	}
	if content == "" {
		return TodoItem{}, fmt.Errorf("todo item %q requires non-empty content", id)
	}
	if !validTodoStatuses[status] {
		return TodoItem{}, fmt.Errorf("todo item %q has invalid status %q", id, status)
	}
	parent := strings.TrimSpace(argString(m, "parent", ""))
	return TodoItem{ID: id, Content: capTodoContent(content), Status: status, Parent: parent}, nil
}

func dedupeTodos(todos []any) []any {
	last := map[string]int{}
	keys := make([]string, len(todos))
	for i, raw := range todos {
		m, _ := raw.(map[string]any)
		id := strings.TrimSpace(argString(m, "id", ""))
		if id == "" {
			id = fmt.Sprintf("__idx_%d", i)
		}
		keys[i] = id
		last[id] = i
	}
	var out []any
	seen := map[string]bool{}
	for i := range todos {
		id := keys[i]
		if last[id] != i || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, todos[i])
	}
	return out
}

func normalizeTodoOrder(items []TodoItem) []TodoItem {
	// Keep input order (priority = list position).
	return items
}

func capTodoContent(s string) string {
	if len(s) <= maxTodoContentChars {
		return s
	}
	keep := maxTodoContentChars - len(todoTruncMarker)
	if keep < 0 {
		keep = 0
	}
	return s[:keep] + todoTruncMarker
}

func todoEqual(a, b []TodoItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
