package plugins

// LaunchConsentKey is (home, event, command) held when allowlist write fails.
type LaunchConsentKey = [3]string

// MakeLaunchConsentKey builds a launch-consent key for a home + spec.
func MakeLaunchConsentKey(homeKey string, spec ShellHookSpec) LaunchConsentKey {
	return LaunchConsentKey{homeKey, spec.Event, spec.Command}
}

// LaunchConsentPair extracts the (event, command) allowlist pair from a launch key.
func LaunchConsentPair(k LaunchConsentKey) [2]string {
	return [2]string{k[1], k[2]}
}

// ComputeLaunchConsentAdds is accept_for_launch's in-memory update set:
// consented specs whose (event, command) is not yet in the saved allowlist.
// No allowlist write / no register.
func ComputeLaunchConsentAdds(homeKey string, consented []ShellHookSpec, saved map[[2]string]struct{}) map[LaunchConsentKey]struct{} {
	out := map[LaunchConsentKey]struct{}{}
	for _, spec := range consented {
		pair := ConsentPairKey(spec)
		if _, ok := saved[pair]; ok {
			continue
		}
		out[MakeLaunchConsentKey(homeKey, spec)] = struct{}{}
	}
	return out
}

// MergeLaunchConsentIntoAllowed unions launch-consent pairs for home into allowed (sync step).
func MergeLaunchConsentIntoAllowed(homeKey string, launch map[LaunchConsentKey]struct{}, allowed map[[2]string]struct{}) map[[2]string]struct{} {
	out := map[[2]string]struct{}{}
	for k := range allowed {
		out[k] = struct{}{}
	}
	for k := range launch {
		if k[0] != homeKey {
			continue
		}
		out[LaunchConsentPair(k)] = struct{}{}
	}
	return out
}

// PruneLaunchConsentNowSaved drops launch keys whose pair is now in the allowlist.
func PruneLaunchConsentNowSaved(homeKey string, launch map[LaunchConsentKey]struct{}, saved map[[2]string]struct{}) map[LaunchConsentKey]struct{} {
	out := map[LaunchConsentKey]struct{}{}
	for k := range launch {
		if k[0] == homeKey {
			if _, ok := saved[LaunchConsentPair(k)]; ok {
				continue
			}
		}
		out[k] = struct{}{}
	}
	return out
}

// ConfiguredLaunchKeys is {(home, event, command)} for current specs.
func ConfiguredLaunchKeys(homeKey string, specs []ShellHookSpec) map[LaunchConsentKey]struct{} {
	out := map[LaunchConsentKey]struct{}{}
	for _, s := range specs {
		out[MakeLaunchConsentKey(homeKey, s)] = struct{}{}
	}
	return out
}

// PruneLaunchConsentNotConfigured drops this home's launch keys absent from configured specs.
func PruneLaunchConsentNotConfigured(homeKey string, launch, configured map[LaunchConsentKey]struct{}) map[LaunchConsentKey]struct{} {
	out := map[LaunchConsentKey]struct{}{}
	for k := range launch {
		if k[0] == homeKey {
			if _, ok := configured[k]; !ok {
				continue
			}
		}
		out[k] = struct{}{}
	}
	return out
}

// SelectSyncWantedSpecs is sync_from_config's wanted list: accept OR pair in allowed.
// Also returns skip warnings for first-time not-allowlisted (caller tracks skip-logged).
func SelectSyncWantedSpecs(specs []ShellHookSpec, allowed map[[2]string]struct{}, accept bool, homeKey, allowlistPath string, alreadySkipLogged map[LaunchConsentKey]struct{}) (wanted []ShellHookSpec, newSkipWarnings []string, newSkipKeys map[LaunchConsentKey]struct{}) {
	newSkipKeys = map[LaunchConsentKey]struct{}{}
	for _, spec := range specs {
		pair := ConsentPairKey(spec)
		if accept {
			wanted = append(wanted, spec)
			continue
		}
		if _, ok := allowed[pair]; ok {
			wanted = append(wanted, spec)
			continue
		}
		sk := MakeLaunchConsentKey(homeKey, spec)
		if _, logged := alreadySkipLogged[sk]; !logged {
			newSkipKeys[sk] = struct{}{}
			newSkipWarnings = append(newSkipWarnings, ShellHookNotAllowlistedSyncWarning(spec.Event, spec.Command, allowlistPath))
		}
	}
	return wanted, newSkipWarnings, newSkipKeys
}

// RegistrationKeySet converts specs to the _key set used by _wire / stale detection.
func RegistrationKeySet(homeKey string, specs []ShellHookSpec) map[[4]string]struct{} {
	out := map[[4]string]struct{}{}
	for _, s := range specs {
		out[ShellHookRegistrationKey(homeKey, s)] = struct{}{}
	}
	return out
}

// SelectNewWireSpecs returns specs not already in registered (idempotent _wire selection).
func SelectNewWireSpecs(homeKey string, specs []ShellHookSpec, registered map[[4]string]struct{}) []ShellHookSpec {
	var out []ShellHookSpec
	for _, s := range specs {
		k := ShellHookRegistrationKey(homeKey, s)
		if _, ok := registered[k]; ok {
			continue
		}
		out = append(out, s)
	}
	return out
}

// ComputeStaleRegistrationKeys returns this home's registered keys not in keep (wanted).
func ComputeStaleRegistrationKeys(homeKey string, registered, keep map[[4]string]struct{}) map[[4]string]struct{} {
	stale := map[[4]string]struct{}{}
	for k := range registered {
		if k[0] != homeKey {
			continue
		}
		if _, ok := keep[k]; ok {
			continue
		}
		stale[k] = struct{}{}
	}
	return stale
}

// ForgetHomeRegistrationKeys drops keys belonging to homeKey (re_register_config_hooks shape).
func ForgetHomeRegistrationKeys(homeKey string, registered map[[4]string]struct{}) map[[4]string]struct{} {
	out := map[[4]string]struct{}{}
	for k := range registered {
		if k[0] == homeKey {
			continue
		}
		out[k] = struct{}{}
	}
	return out
}

// SyncShouldSuspendRemoval is sync's "adds but never removes" gate.
func SyncShouldSuspendRemoval(allowlistReadable, hooksComplete bool) bool {
	return !(allowlistReadable && hooksComplete)
}

// SyncPlan is the pure selection result of one sync_from_config pass (no wire / no write).
type SyncPlan struct {
	Wanted           []ShellHookSpec
	NewWire          []ShellHookSpec
	Stale            map[[4]string]struct{}
	LaunchAfterPrune map[LaunchConsentKey]struct{}
	SuspendRemoval   bool
	SuspendWarning   string
	SkipWarnings     []string
	UnregisterInfos  []string
}

// PlanShellHookSync computes sync_from_config selection over fixtures (no manager / no FS write).
func PlanShellHookSync(
	homeKey string,
	specs []ShellHookSpec,
	hooksComplete bool,
	savedAllowlist map[[2]string]struct{},
	allowlistReadable bool,
	launch map[LaunchConsentKey]struct{},
	registered map[[4]string]struct{},
	accept bool,
	allowlistPath string,
	alreadySkipLogged map[LaunchConsentKey]struct{},
) SyncPlan {
	launch = PruneLaunchConsentNowSaved(homeKey, launch, savedAllowlist)
	allowed := MergeLaunchConsentIntoAllowed(homeKey, launch, savedAllowlist)
	wanted, skips, _ := SelectSyncWantedSpecs(specs, allowed, accept, homeKey, allowlistPath, alreadySkipLogged)
	plan := SyncPlan{
		Wanted:         wanted,
		NewWire:        SelectNewWireSpecs(homeKey, wanted, registered),
		SkipWarnings:   skips,
		SuspendRemoval: SyncShouldSuspendRemoval(allowlistReadable, hooksComplete),
	}
	if plan.SuspendRemoval {
		plan.SuspendWarning = ShellHooksRemovalSuspendedWarning(!allowlistReadable)
		plan.LaunchAfterPrune = launch
		return plan
	}
	configured := ConfiguredLaunchKeys(homeKey, specs)
	plan.LaunchAfterPrune = PruneLaunchConsentNotConfigured(homeKey, launch, configured)
	keep := RegistrationKeySet(homeKey, wanted)
	plan.Stale = ComputeStaleRegistrationKeys(homeKey, registered, keep)
	for k := range plan.Stale {
		// k = (home, event, matcher, command)
		plan.UnregisterInfos = append(plan.UnregisterInfos, ShellHookUnregisteredInfo(k[1], k[3]))
	}
	return plan
}

// RecordConsentFromConfigFixture is record_consent_from_config over fixtures (prompt path simulated).
// Uses DecideShellHookRegistration + SelectConsentedSpecs; no allowlist read/write.
func RecordConsentFromConfigFixture(
	cfg map[string]any,
	safeWorker, hermesSafeMode bool,
	savedAllowlist map[[2]string]struct{},
	acceptHooks bool,
	isTTY bool,
	answers map[[2]string]string,
) []ShellHookSpec {
	specs, _, skip, _ := DecideShellHookRegistration(cfg, safeWorker, hermesSafeMode)
	if skip != SkipNone && skip != SkipNoTargets {
		return nil
	}
	if len(specs) == 0 {
		return nil
	}
	accept := acceptHooks || ResolveEffectiveAccept(cfg, false, false, false)
	return SelectConsentedSpecs(specs, savedAllowlist, accept, true, isTTY, answers)
}
