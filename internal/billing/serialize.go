package billing

// SerializeState is official tui_gateway.billing_view._serialize_billing_state.
func SerializeState(state State, freeTierAccount bool) map[string]any {
	var freeModel any
	if freeTierAccount {
		freeModel = "nous/welcome" // GUEST_MODEL; only when free_tier_account
	}
	var card any
	if state.Card != nil {
		card = map[string]any{
			"brand": state.Card.Brand, "last4": state.Card.Last4,
			"masked": state.Card.Masked(), "display": state.Card.Display(),
			"resolved_via": state.Card.ResolvedVia,
		}
	}
	presets := state.ChargePresets
	if presets == nil {
		presets = []string{}
	}
	presetDisp := make([]any, 0, len(presets))
	for _, p := range presets {
		pp := p
		presetDisp = append(presetDisp, FormatMoney(&pp))
	}
	usage := map[string]any{"available": false}
	if state.LoggedIn {
		// Without HERMES_DEV_CREDITS_FIXTURE / portal, serialize unavailable with ok.
		usage = map[string]any{"ok": true, "available": false}
	}
	return map[string]any{
		"ok": true, "logged_in": state.LoggedIn,
		"free_tier_account": freeTierAccount, "free_tier_model": freeModel,
		"org_name": state.OrgName, "org_slug": state.OrgSlug, "role": state.Role,
		"is_admin": state.IsAdmin(), "can_change_plan": state.CanChangePlan(),
		"can_charge": state.CanCharge(),
		"balance_usd": WireStr(state.BalanceUSD), "balance_display": FormatMoney(state.BalanceUSD),
		"cli_billing_enabled": state.CLIBillingEnabled,
		"charge_presets": presets, "charge_presets_display": presetDisp,
		"min_usd": WireStr(state.MinUSD), "max_usd": WireStr(state.MaxUSD),
		"card": card, "payment_method": state.PaymentMethod,
		"monthly_cap": state.MonthlyCap, "auto_reload": state.AutoReload,
		"keep_going_on_credits": state.KeepGoingOnCredits,
		"portal_url": state.PortalURL, "error": state.Error,
		"usage": usage, "plan_usage": nil,
	}
}

// SerializeSubscriptionLoggedOut is the fail-open subscription.state envelope.
func SerializeSubscriptionLoggedOut() map[string]any {
	return map[string]any{
		"ok": true, "logged_in": false, "is_admin": false, "can_change_plan": false,
		"org_name": nil, "org_id": nil, "role": nil, "context": "personal",
		"current": nil, "tiers": []any{}, "portal_url": nil, "error": nil,
		"usage": map[string]any{"available": false}, "plan_usage": nil,
	}
}

// SerializeUsageUnavailable is usage.bars fail-open.
func SerializeUsageUnavailable() map[string]any {
	return map[string]any{"ok": true, "available": false}
}
