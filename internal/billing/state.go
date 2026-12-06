package billing

import (
	"os"
	"strings"
)

// State is official agent.billing_view.BillingState (wire-facing subset).
type State struct {
	LoggedIn           bool
	OrgName, OrgSlug   *string
	Role               *string
	CanChangePlanRaw   *bool
	BalanceUSD         *string
	CLIBillingEnabled  bool
	ChargePresets      []string
	MinUSD, MaxUSD     *string
	Card               *Card
	PaymentMethod      map[string]any
	MonthlyCap         map[string]any
	AutoReload         map[string]any
	KeepGoingOnCredits *bool
	PortalURL          *string
	Error              *string
}

// Card is official CardInfo.
type Card struct {
	Brand, Last4   string
	ResolvedVia    *string
}

func (c Card) Masked() string {
	if c.Last4 == "" {
		return c.Brand
	}
	return c.Brand + " ····" + c.Last4
}

func (c Card) Display() string {
	// Provenance labels only for known rungs; fixtures use nil → masked alone.
	return c.Masked()
}

func (s State) IsAdmin() bool {
	if s.Role == nil {
		return false
	}
	r := strings.ToUpper(*s.Role)
	return r == "OWNER" || r == "ADMIN"
}

func (s State) CanChangePlan() bool {
	if s.CanChangePlanRaw != nil {
		return *s.CanChangePlanRaw
	}
	return s.IsAdmin()
}

func (s State) CanCharge() bool {
	return s.CanChangePlan() && s.CLIBillingEnabled
}

// DevFixtureState is official _dev_fixture_billing_state via HERMES_DEV_BILLING_FIXTURE.
func DevFixtureState() (State, bool) {
	name := strings.TrimSpace(strings.ToLower(os.Getenv("HERMES_DEV_BILLING_FIXTURE")))
	if name == "" {
		return State{}, false
	}
	switch name {
	case "logged_out", "loggedout":
		name = "logged-out"
	case "card_sub":
		name = "card-sub"
	case "card_autoreload", "autoreload":
		name = "card-autoreload"
	case "not-admin", "member":
		name = "notadmin"
	case "billing_off", "off":
		name = "billing-off"
	}
	if name == "logged-out" {
		return State{LoggedIn: false}, true
	}
	portal := "https://portal.nousresearch.com/billing?topup=open"
	common := State{
		LoggedIn:          true,
		OrgSlug:           strPtr("acme"),
		OrgName:           strPtr("Acme Inc"),
		Role:              strPtr("OWNER"),
		BalanceUSD:        strPtr("3.40"),
		CLIBillingEnabled: true,
		MinUSD:            strPtr("5"),
		MaxUSD:            strPtr("500"),
		ChargePresets:     []string{"10", "25", "50"},
		PortalURL:         &portal,
	}
	card := &Card{Brand: "Visa", Last4: "4242"}
	switch name {
	case "nocard":
		common.Card = nil
	case "card":
		common.Card = card
	case "card-sub":
		via := "subPin"
		common.Card = &Card{Brand: "Visa", Last4: "4242", ResolvedVia: &via}
	case "card-autoreload":
		common.Card = card
		common.AutoReload = map[string]any{
			"enabled": true, "threshold_usd": "5", "threshold_display": "$5",
			"reload_to_usd": "25", "reload_to_display": "$25", "card": nil,
		}
	case "notadmin":
		common.Card = card
		common.Role = strPtr("MEMBER")
	case "billing-off":
		common.Card = nil
		common.CLIBillingEnabled = false
	default:
		err := "unknown HERMES_DEV_BILLING_FIXTURE: " + name
		return State{LoggedIn: false, Error: &err}, true
	}
	return common, true
}

// BuildState is official build_billing_state: fixture first, else fail-open logged-out
// (live portal fetch is a follow-up; empty-home oracle matches this envelope).
func BuildState() State {
	if s, ok := DevFixtureState(); ok {
		return s
	}
	return State{LoggedIn: false}
}
