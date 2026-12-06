package cli

import (
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func init() {
	Register("kanban swarm", cmdKanbanSwarm)
}

func cmdKanbanSwarm(c *Ctx) int {
	// Official kanban_command calls init_db before the handler, so validation
	// errors still leave an initialized empty board DB for watchers.
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	rawWorkers := listArgStrings(c, "worker")
	workers := make([]kanban.SwarmWorkerSpec, 0, len(rawWorkers))
	for _, raw := range rawWorkers {
		spec, err := kanban.ParseWorkerArg(raw)
		if err != nil {
			fmt.Fprintf(c.Stderr, "kanban swarm: %v\n", err)
			return 2
		}
		workers = append(workers, spec)
	}
	if len(workers) == 0 {
		fmt.Fprintln(c.Stderr, "kanban swarm: at least one --worker is required")
		return 2
	}
	createdBy := strArg(c, "created_by")
	if createdBy == "" {
		createdBy = kanban.ProfileAuthor()
	}
	var idem *string
	if s := strArg(c, "idempotency_key"); s != "" {
		idem = &s
	}
	var tenant *string
	if s := strArg(c, "tenant"); s != "" {
		tenant = &s
	}
	created, err := kanban.CreateSwarm(db, kanban.CreateSwarmOpts{
		Goal: strArg(c, "goal"), Workers: workers,
		VerifierAssignee: strArg(c, "verifier"), SynthesizerAssignee: strArg(c, "synthesizer"),
		Tenant: tenant, CreatedBy: createdBy, Priority: intArg(c, "priority", 0),
		IdempotencyKey: idem,
	})
	if err != nil {
		// Match kanban_command wrapping ValueError/RuntimeError as "kanban: …"
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if boolArg(c, "json") {
		printPyJSON(c.Stdout, created)
		return 0
	}
	fmt.Fprintf(c.Stdout, "Swarm root: %s\nWorkers: %s\nVerifier: %s\nSynthesizer: %s\n",
		created.RootID, strings.Join(created.WorkerIDs, ", "), created.VerifierID, created.SynthesizerID)
	return 0
}
