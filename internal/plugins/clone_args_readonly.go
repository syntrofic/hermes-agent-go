package plugins

// PluginUpdateAutostashMessage is the -m message for _autostash_dirty_tree stash push.
const PluginUpdateAutostashMessage = "hermes-plugin-update-autostash"

// AutostashPushArgs is the git argv for stash push (no spawn).
func AutostashPushArgs() []string {
	return []string{"stash", "push", "--include-untracked", "-m", PluginUpdateAutostashMessage}
}

// ClonePluginRepoArgs is the fixture git-clone argv for _clone_plugin_repo
// (no spawn / no network). scrubbedURL must already be credential-free TESTONLY.
func ClonePluginRepoArgs(scrubbedURL, dest string, revision string, subdir string) []string {
	args := []string{"clone", "--depth", "1"}
	if subdir != "" {
		args = append(args, "--filter=blob:none")
	}
	if revision != "" || subdir != "" {
		args = append(args, "--no-checkout")
	}
	args = append(args, scrubbedURL, dest)
	return args
}

// ClonePluginRepo outcomes for PlanClonePluginRepoArgs.
const (
	CloneRepoGitMissing = "git_missing"
	CloneRepoWouldClone = "would_clone"
)

// ClonePluginRepoPlan is the early plan for _clone_plugin_repo (no clone).
type ClonePluginRepoPlan struct {
	Outcome string
	Message string
	Args    []string // set when Outcome == CloneRepoWouldClone
}

// PlanClonePluginRepoArgs admits git-missing, else returns the would-be clone argv.
// gitAvailable is a fixture flag (no PATH probe). No network / no write.
func PlanClonePluginRepoArgs(gitAvailable bool, scrubbedURL, dest, revision, subdir string) ClonePluginRepoPlan {
	if !gitAvailable {
		return ClonePluginRepoPlan{
			Outcome: CloneRepoGitMissing,
			Message: GitNotInstalledOrNotInPATH(),
		}
	}
	return ClonePluginRepoPlan{
		Outcome: CloneRepoWouldClone,
		Args:    ClonePluginRepoArgs(scrubbedURL, dest, revision, subdir),
	}
}
