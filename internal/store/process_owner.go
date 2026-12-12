package store

// OwnsProcessResult mirrors the retained-process reader's lineage check.
// A branch or delegated child never inherits its parent's process results.
func (db *DB) OwnsProcessResult(owner, parent string) bool {
	return owner != "" && parent != "" && (owner == parent || db.lineageTip(parent) == owner)
}
