package cli

import (
	"database/sql"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

var profileFindingLabels = map[string]string{
	"mislabelled":             "profile_name disagrees with the row's own session key",
	"wrong_store":             "rows in another profile's store",
	"legacy_main":             "legacy agent:main rows inside a named profile's store",
	"stale_receipt":           "local/API receipts an older repair left on agent:main",
	"unclaimed_namespace":     "rows keyed to a profile that does not exist",
	"crossed_parent":          "parent_session_id crossing profile namespaces",
	"routing_stray":           "routing rows outside the default store",
	"routing_unclaimed":       "routing rows for a profile that does not exist",
	"topic_profile_less":      "Telegram topic bindings without their bot's profile",
	"voice_profile_less":      "voice-mode entries without their bot's profile",
	"sessions_json_unclaimed": "sessions.json entries for a profile that does not exist",
}

type repairProfile struct {
	name, dir  string
	standalone bool
	db         *store.DB
	sessions   []store.ProfileSession
}

type profileFix func() (map[string]int, error)
type profileFinding struct {
	Kind    string  `json:"kind"`
	Store   string  `json:"store"`
	Subject string  `json:"subject"`
	Detail  string  `json:"detail"`
	Action  *string `json:"action"`
	Reason  *string `json:"reason"`
	fix     profileFix
}

type profileMoveBatch struct {
	items []*store.ProfileMove
	ran   bool
	err   error
}
type profileRepairPlan struct {
	stores    []*repairProfile
	byName    map[string]*repairProfile
	findings  []profileFinding
	legacy    string
	multiplex bool
	count     int
}

func (p *profileRepairPlan) add(kind string, s *repairProfile, id, detail, decision string, fix profileFix) {
	finding := profileFinding{Kind: kind, Store: s.name, Subject: id, Detail: detail, fix: fix}
	if fix != nil {
		finding.Action = &decision
		p.count++
	} else {
		finding.Reason = &decision
	}
	p.findings = append(p.findings, finding)
}

func profileObject(path string) *pyval.Map {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	value, err := pyval.FromJSON([]byte(strings.TrimPrefix(string(b), "\ufeff")))
	if err != nil {
		return nil
	}
	obj, _ := value.(*pyval.Map)
	return obj
}

func profileGatewayFlags(dir string) (standalone, multi bool) {
	if cfg, err := config.LoadUser(filepath.Join(dir, "config.yaml")); err == nil {
		opt, _ := config.GetNested(cfg, []string{"gateway", "standalone"})
		standalone = opt == true || strings.EqualFold(fmt.Sprint(opt), "true")
		for _, keys := range [][]string{{"multiplex_profiles"}, {"gateway", "multiplex_profiles"}} {
			if val, ok := config.GetNested(cfg, keys); ok && val != nil {
				multi = true
			}
		}
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GATEWAY_MULTIPLEX_PROFILES"))) {
	case "true", "yes", "1", "on", "false", "no", "0", "off":
		multi = true
	}
	if gateway.ProbeHome(dir).Running {
		if status := profileObject(filepath.Join(dir, "gateway_state.json")); status != nil {
			if served, ok := status.M["served_profiles"].([]any); ok {
				multi = len(served) > 0
			}
		}
	}
	return
}

func newProfileRepairPlan(legacy string) *profileRepairPlan {
	p := &profileRepairPlan{legacy: legacy, byName: map[string]*repairProfile{}, findings: []profileFinding{}}
	for index, dir := range append([]string{home.DefaultRoot()}, namedProfileDirs(false)...) {
		s := &repairProfile{name: filepath.Base(dir), dir: dir}
		standalone, multiplex := profileGatewayFlags(dir)
		if index == 0 {
			s.name = "default"
			p.multiplex = multiplex
		} else {
			s.standalone = standalone
		}
		p.stores = append(p.stores, s)
		p.byName[s.name] = s
	}
	return p
}

func (p *profileRepairPlan) close() {
	for _, s := range p.stores {
		if s.db != nil {
			s.db.Close()
			s.db = nil
		}
	}
}

func (p *profileRepairPlan) liveGateways() []string {
	var lives []string
	for _, s := range p.stores {
		if snapshot := gateway.ProbeHome(s.dir); snapshot.Running {
			lives = append(lives, fmt.Sprintf("%s (pid %d)", s.name, snapshot.PIDs[0]))
		}
	}
	return lives
}

func (p *profileRepairPlan) scan() error {
	for _, s := range p.stores {
		path := store.DefaultPath(s.dir)
		if !store.Exists(path) {
			continue
		}
		db, err := store.OpenReadOnly(path)
		if err != nil {
			return err
		}
		s.db = db
		if s.sessions, err = db.ProfileSessions(); err != nil {
			return err
		}
		if err = p.scanSessions(s); err != nil {
			return err
		}
		if err = p.scanTopics(s); err != nil {
			return err
		}
	}
	for _, s := range p.stores {
		if s.db != nil && !s.standalone {
			if err := p.scanRoutes(s); err != nil {
				return err
			}
		}
	}
	p.scanMirrors()
	return nil
}

func profileChange(label string, result sql.Result, err error) (map[string]int, error) {
	if err != nil {
		return nil, err
	}
	n, err := result.RowsAffected()
	return map[string]int{label: int(n)}, err
}

func (s *repairProfile) update(label, query string, args ...any) profileFix {
	return func() (map[string]int, error) {
		result, err := s.db.SQL.Exec(query, args...)
		return profileChange(label, result, err)
	}
}

// A ledgered member prevents its entire moving lineage from being split.
func heldProfileMoves(moving map[string]store.ProfileSession) map[string]string {
	adjacency := map[string][]string{}
	for id, row := range moving {
		if _, ok := moving[row.Parent]; ok {
			adjacency[id] = append(adjacency[id], row.Parent)
			adjacency[row.Parent] = append(adjacency[row.Parent], id)
		}
	}
	held := map[string]string{}
	for _, id := range slices.Sorted(maps.Keys(moving)) {
		if !moving[id].Ledgered || held[id] != "" {
			continue
		}
		queue := []string{id}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if held[cur] != "" {
				continue
			}
			if moving[cur].Ledgered {
				held[cur] = "has gateway admission/worker history, which a move cannot carry"
			} else {
				held[cur] = fmt.Sprintf("its lineage holds %s, which has gateway admission/worker history", id)
			}
			queue = append(queue, adjacency[cur]...)
		}
	}
	return held
}

func (p *profileRepairPlan) scanSessions(s *repairProfile) error {
	moving := map[string]store.ProfileSession{}
	batches := map[string]*profileMoveBatch{}
	for _, row := range s.sessions {
		owner := store.SessionKeyProfile(row.Key)
		if owner == s.name || p.byName[owner] == nil || owner == "default" && (s.standalone || p.legacy != "move") {
			continue
		}
		moving[row.ID] = row
	}
	held := heldProfileMoves(moving)
	for _, row := range s.sessions {
		owner := store.SessionKeyProfile(row.Key)
		if owner == s.name {
			continue
		}
		detail := fmt.Sprintf("key %s (%d messages) sits in the %s store", pyval.Repr(row.Key), row.Messages, s.name)
		if reason := held[row.ID]; reason != "" {
			p.add("wrong_store", s, row.ID, detail, reason, nil)
			continue
		}
		kind := "wrong_store"
		if owner == "default" {
			if s.standalone {
				continue
			}
			kind = "legacy_main"
			detail = fmt.Sprintf("legacy default-namespace key %s (%d messages) in the %s store", pyval.Repr(row.Key), row.Messages, s.name)
			switch p.legacy {
			case "rekey":
				p.add(kind, s, row.ID, detail, "rekey to agent:"+s.name+":", func() (map[string]int, error) {
					n, err := s.db.RekeyProfile(row.ID, s.name)
					return map[string]int{"rekeyed": n}, err
				})
				continue
			case "move":
			default:
				p.add(kind, s, row.ID, detail, "either a standalone gateway's own history (--legacy-main rekey) or a default chat that leaked in (--legacy-main move); the row cannot say which", nil)
				continue
			}
		}
		dst := p.byName[owner]
		if dst == nil {
			p.add("unclaimed_namespace", s, row.ID, detail, fmt.Sprintf("no live profile named %s; create it, then rerun, or `hermes profile migrate-identity %s <target>`", pyval.Repr(owner), owner), nil)
			continue
		}
		if batches[owner] == nil {
			batches[owner] = &profileMoveBatch{}
		}
		batch := batches[owner]
		move := &store.ProfileMove{Session: row, Profile: owner}
		batch.items = append(batch.items, move)
		p.add(kind, s, row.ID, detail, "move to the "+owner+" store", func() (map[string]int, error) {
			if !batch.ran {
				batch.ran = true
				batch.err = s.db.MoveProfileSessions(dst.db, batch.items)
			}
			if batch.err != nil {
				return nil, batch.err
			}
			counts := map[string]int{move.Status: 1}
			if move.Moved {
				counts["moved"] = 1
			}
			return counts, nil
		})
	}
	if s.name != "default" && !s.standalone {
		ids, err := s.db.StaleReceiptIDs(s.name)
		if err != nil {
			return err
		}
		for _, id := range ids {
			p.add("stale_receipt", s, id, "session row is on agent:"+s.name+": but its receipt still routes agent:main:", "rekey the receipt to agent:"+s.name+":", func() (map[string]int, error) {
				_, err := s.db.RekeyProfile(id, s.name)
				return map[string]int{"receipts_rekeyed": 1}, err
			})
		}
	}
	for _, r := range s.sessions {
		owner := store.SessionKeyProfile(r.Key)
		if _, ok := moving[r.ID]; ok || r.Label == "" || r.Label == owner || s.name != "default" && strings.HasPrefix(r.Key, "agent:main:") {
			continue
		}
		p.add("mislabelled", s, r.ID, fmt.Sprintf("profile_name=%s but key %s belongs to %s", pyval.Repr(r.Label), pyval.Repr(r.Key), pyval.Repr(owner)), "relabel to "+pyval.Repr(owner),
			s.update("relabelled", "UPDATE sessions SET profile_name=? WHERE id=? AND session_key=? AND trim(profile_name)=?", owner, r.ID, r.Key, r.Label))
	}
	for _, r := range s.sessions {
		owner, parent := store.SessionKeyProfile(r.Key), store.SessionKeyProfile(r.ParentKey)
		if _, ok := moving[r.ID]; ok || parent == "" || parent == owner {
			continue
		}
		p.add("crossed_parent", s, r.ID, fmt.Sprintf("%s row inherits from parent %s keyed under %s", pyval.Repr(owner), r.Parent, pyval.Repr(parent)), "sever parent_session_id",
			s.update("severed", "UPDATE sessions SET parent_session_id=NULL WHERE id=? AND session_key=? AND parent_session_id=? AND EXISTS(SELECT 1 FROM sessions p WHERE p.id=? AND p.session_key=?)", r.ID, r.Key, r.Parent, r.Parent, r.ParentKey))
	}
	return nil
}

func (p *profileRepairPlan) scanTopics(s *repairProfile) error {
	var ok bool
	err := s.db.SQL.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('telegram_dm_topic_bindings') WHERE name='profile_name')").Scan(&ok)
	if err != nil || !ok {
		return err
	}
	rows, err := s.db.SQL.Query("SELECT chat_id,thread_id,COALESCE(session_key,'') FROM telegram_dm_topic_bindings WHERE profile_name='default' ORDER BY chat_id,thread_id")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var chat, thread, key string
		if err = rows.Scan(&chat, &thread, &key); err != nil {
			return err
		}
		if owner := store.SessionKeyProfile(key); owner != "" && owner != "default" {
			p.add("topic_profile_less", s, "chat "+chat+" thread "+thread, "telegram topic binding labelled 'default' but keyed "+pyval.Repr(key), "relabel to "+pyval.Repr(owner),
				func() (map[string]int, error) { return s.db.RelabelTopic(chat, thread, key) })
		}
	}
	return rows.Err()
}

func (p *profileRepairPlan) scanRoutes(s *repairProfile) error {
	rows, err := s.db.SQL.Query("SELECT scope,session_key,entry_json FROM gateway_routing ORDER BY scope,session_key")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var scope, key, entry string
		if err = rows.Scan(&scope, &key, &entry); err != nil {
			return err
		}
		owner := store.SessionKeyProfile(key)
		if owner == "" {
			continue
		}
		subject := key + " (scope " + pyval.Repr(scope) + ")"
		if s.name == "default" {
			if p.byName[owner] == nil {
				p.add("routing_unclaimed", s, subject, "routing row for a namespace no live profile claims ("+pyval.Repr(owner)+"); every inbound event on it logs a missing-profile error", "delete",
					s.update("routing_deleted", "DELETE FROM gateway_routing WHERE scope=? AND session_key=? AND entry_json=?", scope, key, entry))
			}
			continue
		}
		if scope == "" && !(owner == "default" && p.legacy == "move") || owner == s.name && !p.multiplex {
			continue
		}
		p.add("routing_stray", s, subject, "routing row in the "+s.name+" store; the index lives in the default store", "move to the default store (existing row there wins)", func() (map[string]int, error) {
			candidates := []string{key}
			if strings.HasPrefix(key, "agent:main:") {
				candidates = append(candidates, store.ProfileNamespace(s.name)+strings.TrimPrefix(key, "agent:main:"))
			}
			for _, route := range candidates {
				var current string
				var updated float64
				err := s.db.SQL.QueryRow("SELECT entry_json,updated_at FROM gateway_routing WHERE scope=? AND session_key=?", scope, route).Scan(&current, &updated)
				if err == sql.ErrNoRows {
					continue
				}
				if err != nil {
					return nil, err
				}
				result, err := p.stores[0].db.SQL.Exec("INSERT OR IGNORE INTO gateway_routing(scope,session_key,entry_json,updated_at) VALUES(?,?,?,?)", scope, route, current, updated)
				if err != nil {
					return nil, err
				}
				n, err := result.RowsAffected()
				if err != nil {
					return nil, err
				}
				counts, err := s.update("routing_deleted", "DELETE FROM gateway_routing WHERE scope=? AND session_key=? AND entry_json=? AND updated_at=?", scope, route, current, updated)()
				if err != nil {
					return nil, err
				}
				counts["routing_adopted"] = int(n)
				return counts, nil
			}
			return nil, nil
		})
	}
	return rows.Err()
}

func repairMirror(path, key, destination string) profileFix {
	return func() (map[string]int, error) {
		obj := profileObject(path)
		if obj == nil {
			return nil, fmt.Errorf("cannot read %s", path)
		}
		v, exists := obj.Get(key)
		if !exists {
			return nil, nil
		}
		obj.Delete(key)
		label := "sessions_json_dropped"
		if destination != "" {
			label = "voice_rekeyed"
			if _, exists := obj.Get(destination); !exists {
				obj.Set(destination, v)
			}
		}
		if err := atomicWriteFile(path, []byte(pyJSONIndent2(obj)+"\n")); err != nil {
			return nil, err
		}
		return map[string]int{label: 1}, os.Chmod(path, 0600)
	}
}

func (p *profileRepairPlan) scanMirrors() {
	root := p.stores[0]
	voice := filepath.Join(root.dir, "gateway_voice_mode.json")
	if data := profileObject(voice); data != nil {
		owners := map[string]map[string]bool{}
		for _, s := range p.stores {
			for _, row := range s.sessions {
				if row.Chat == "" {
					continue
				}
				key := row.Platform + ":" + row.Chat
				if owners[key] == nil {
					owners[key] = map[string]bool{}
				}
				owners[key][store.SessionKeyProfile(row.Key)] = true
			}
		}
		for _, key := range slices.Sorted(maps.Keys(data.M)) {
			names := owners[key]
			if strings.Count(key, ":") != 1 || len(names) == 0 || names["default"] {
				continue
			}
			sorted := slices.Sorted(maps.Keys(names))
			if len(sorted) > 1 {
				list := make([]any, len(sorted))
				for i, v := range sorted {
					list[i] = v
				}
				p.add("voice_profile_less", root, key, "voice mode entry without a profile; chat is held by "+pyval.Repr(list), "more than one non-default bot speaks in this chat", nil)
			} else {
				owner := sorted[0]
				p.add("voice_profile_less", root, key, "voice mode "+pyval.Repr(data.M[key])+" without a profile; chat is held only by "+pyval.Repr(owner), "rekey to "+owner+":"+key, repairMirror(voice, key, owner+":"+key))
			}
		}
	}
	mirror := filepath.Join(root.dir, "sessions", "sessions.json")
	if data := profileObject(mirror); data != nil {
		for _, key := range slices.Sorted(maps.Keys(data.M)) {
			owner := store.SessionKeyProfile(key)
			if owner == "" || p.byName[owner] != nil {
				continue
			}
			p.add("sessions_json_unclaimed", root, key, "sessions.json mirror entry for a namespace no live profile claims ("+pyval.Repr(owner)+"); the legacy import re-injects it into routing on every boot", "delete entry", repairMirror(mirror, key, ""))
		}
	}
}

func (p *profileRepairPlan) print(c *Ctx, names []string) {
	fmt.Fprintf(c.Stdout, "Scanned %d profile store(s): %s\n", len(names), strings.Join(names, ", "))
	grouped := map[string][]profileFinding{}
	var order []string
	for _, f := range p.findings {
		if len(grouped[f.Kind]) == 0 {
			order = append(order, f.Kind)
		}
		grouped[f.Kind] = append(grouped[f.Kind], f)
	}
	for _, kind := range order {
		fmt.Fprintf(c.Stdout, "\n%s (%d):\n", profileFindingLabels[kind], len(grouped[kind]))
		for _, f := range grouped[kind] {
			fmt.Fprintf(c.Stdout, "  [%s] %s\n      %s\n", f.Store, f.Subject, f.Detail)
			if f.Action != nil {
				fmt.Fprintln(c.Stdout, "      →", *f.Action)
			} else {
				fmt.Fprintln(c.Stdout, "      ✗ not repaired —", *f.Reason)
			}
		}
	}
}

type profileRepairFailure struct {
	Kind    string `json:"kind"`
	Subject string `json:"subject"`
	Error   string `json:"error"`
}
type profileRepairResults struct {
	Snapshots map[string]string      `json:"snapshots"`
	Totals    map[string]int         `json:"totals"`
	Failures  []profileRepairFailure `json:"failures"`
}

func (p *profileRepairPlan) apply() (profileRepairResults, error) {
	result := profileRepairResults{map[string]string{}, map[string]int{}, []profileRepairFailure{}}
	p.close()
	for _, s := range p.stores {
		path := store.DefaultPath(s.dir)
		if !store.Exists(path) {
			continue
		}
		if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() {
			return result, fmt.Errorf("unsafe profile database: %s", path)
		}
		if reason := store.MaintenanceRefusal(path, "repair-profiles"); reason != "" {
			return result, fmt.Errorf("%s", reason)
		}
		snap, err := store.ProfileRepairSnapshot(s.dir)
		if err != nil {
			return result, fmt.Errorf("snapshot [%s]: %w", s.name, err)
		}
		result.Snapshots[s.name] = snap
	}
	if len(p.liveGateways()) != 0 {
		return result, fmt.Errorf("a gateway started during repair; no repairs were applied")
	}
	for _, s := range p.stores {
		db, err := store.Open(store.DefaultPath(s.dir))
		if err != nil {
			return result, err
		}
		s.db = db
	}
	for _, f := range p.findings {
		if f.fix == nil {
			continue
		}
		counts, err := f.fix()
		if err != nil {
			result.Failures = append(result.Failures, profileRepairFailure{f.Kind, f.Subject, err.Error()})
			continue
		}
		for key, n := range counts {
			result.Totals[key] += n
		}
	}
	return result, nil
}

func cmdSessionsRepairProfiles(c *Ctx) int {
	apply, asJSON := boolArg(c, "apply"), boolArg(c, "json")
	p := newProfileRepairPlan(strArg(c, "legacy_main"))
	defer p.close()
	if live := p.liveGateways(); apply && len(live) > 0 {
		fmt.Fprintf(c.Stderr, "A gateway is running for: %s. It holds the routing index in memory and would write it back over this repair. Stop it (`hermes gateway stop`), then re-run --apply.\n", strings.Join(live, ", "))
		return 1
	}
	if err := p.scan(); err != nil {
		fmt.Fprintln(c.Stderr, "Error:", err)
		return 1
	}
	var names []string
	for _, s := range p.stores {
		names = append(names, s.name)
	}
	if asJSON && !apply {
		fmt.Fprint(c.Stdout, sessionReportJSON(struct {
			Stores     []string         `json:"stores"`
			Findings   []profileFinding `json:"findings"`
			Repairable int              `json:"repairable"`
		}{names, p.findings, p.count}))
		return 0
	}
	if !asJSON {
		p.print(c, names)
		if len(p.findings) == 0 {
			fmt.Fprintln(c.Stdout, "✓ No crossed-profile state found.")
			return 0
		}
		if !apply {
			fmt.Fprintf(c.Stdout, "\n%d of %d finding(s) can be repaired. Re-run with --apply to perform them.\n", p.count, len(p.findings))
			return 0
		}
	}
	printJSON := func(v any) {
		fmt.Fprint(c.Stdout, sessionReportJSON(struct {
			Findings []profileFinding `json:"findings"`
			Applied  any              `json:"applied"`
		}{p.findings, v}))
	}
	if p.count == 0 {
		if asJSON {
			printJSON(struct{}{})
		} else {
			fmt.Fprintln(c.Stdout, "\nNothing to repair.")
		}
		return 0
	}
	if !boolArg(c, "yes") && !asJSON {
		if code := confirmSessionAction(c, fmt.Sprintf("\nApply %d repair(s)? A snapshot of every store is taken first. [y/N] ", p.count), "Aborted — nothing was changed.", "--yes"); code >= 0 {
			return code
		}
	}
	result, err := p.apply()
	if err != nil {
		fmt.Fprintln(c.Stderr, "Error:", err)
		return 1
	}
	if asJSON {
		printJSON(result)
	} else {
		for _, name := range names {
			if snap, ok := result.Snapshots[name]; ok {
				fmt.Fprintf(c.Stdout, "  snapshot [%s]: %s\n", name, snap)
			}
		}
		var totals []string
		for _, key := range slices.Sorted(maps.Keys(result.Totals)) {
			if n := result.Totals[key]; n > 0 {
				totals = append(totals, fmt.Sprintf("%s=%d", key, n))
			}
		}
		if len(totals) == 0 {
			totals = append(totals, "nothing")
		}
		fmt.Fprintln(c.Stdout, "\nApplied:", strings.Join(totals, ", "))
		for _, failure := range result.Failures {
			fmt.Fprintf(c.Stdout, "  ✗ %s %s: %s\n", failure.Kind, failure.Subject, failure.Error)
		}
		fmt.Fprintln(c.Stdout, "Re-run without --apply to confirm the stores are clean.")
	}
	if len(result.Failures) > 0 {
		return 1
	}
	return 0
}

func init() { Register("sessions repair-profiles", cmdSessionsRepairProfiles) }
