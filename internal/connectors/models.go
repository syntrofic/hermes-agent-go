package connectors

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

var (
	SlugRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	AliasRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
)

type ConnectorRow struct {
	Connector            string   `json:"connector"`
	Enabled              bool     `json:"enabled"`
	Connected            bool     `json:"connected"`
	ConnectionStatus     *string  `json:"connection_status"`
	StatusReason         *string  `json:"status_reason"`
	GatewayDisabledTools []string `json:"gateway_disabled_tools"`
}

func (r *ConnectorRow) UnmarshalJSON(data []byte) error {
	var wire struct {
		Connector             string   `json:"connector"`
		Enabled               *bool    `json:"enabled"`
		Connected             bool     `json:"connected"`
		ConnectionStatus      *string  `json:"connectionStatus"`
		ConnectionStatusSnake *string  `json:"connection_status"`
		StatusReason          *string  `json:"statusReason"`
		StatusReasonSnake     *string  `json:"status_reason"`
		GatewayDisabledTools  []string `json:"disabledTools"`
		DisabledToolsSnake    []string `json:"gateway_disabled_tools"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*r = ConnectorRow{
		Connector: wire.Connector, Enabled: true, Connected: wire.Connected,
		ConnectionStatus: wire.ConnectionStatus, StatusReason: wire.StatusReason,
		GatewayDisabledTools: wire.GatewayDisabledTools,
	}
	if wire.Enabled != nil {
		r.Enabled = *wire.Enabled
	}
	if r.ConnectionStatus == nil {
		r.ConnectionStatus = wire.ConnectionStatusSnake
	}
	if r.StatusReason == nil {
		r.StatusReason = wire.StatusReasonSnake
	}
	if r.GatewayDisabledTools == nil {
		r.GatewayDisabledTools = wire.DisabledToolsSnake
	}
	if r.GatewayDisabledTools == nil {
		r.GatewayDisabledTools = []string{}
	}
	return nil
}

type CatalogRow struct {
	Slug        string  `json:"slug"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Category    string  `json:"category"`
	LogoURL     *string `json:"logo_url"`
}

func (r *CatalogRow) UnmarshalJSON(data []byte) error {
	var wire struct {
		Slug        string  `json:"slug"`
		Name        string  `json:"name"`
		Description string  `json:"description"`
		Category    string  `json:"category"`
		LogoURL     *string `json:"logoUrl"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*r = CatalogRow{Slug: wire.Slug, Name: wire.Name, Description: wire.Description, Category: wire.Category, LogoURL: wire.LogoURL}
	return nil
}

type ToolRow struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Facet       string   `json:"facet"`
	Hints       []string `json:"hints"`
	Categories  []string `json:"categories"`
	NoAuth      bool     `json:"no_auth"`
	Deprecated  bool     `json:"deprecated"`
}

func (r *ToolRow) UnmarshalJSON(data []byte) error {
	var wire struct {
		Slug        string   `json:"slug"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Facet       string   `json:"facet"`
		Hints       []string `json:"hints"`
		Categories  []string `json:"categories"`
		NoAuth      *bool    `json:"noAuth"`
		NoAuthSnake *bool    `json:"no_auth"`
		Deprecated  bool     `json:"deprecated"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*r = ToolRow{Slug: wire.Slug, Name: wire.Name, Description: wire.Description, Facet: wire.Facet, Hints: wire.Hints, Categories: wire.Categories, Deprecated: wire.Deprecated}
	if wire.NoAuth != nil {
		r.NoAuth = *wire.NoAuth
	} else if wire.NoAuthSnake != nil {
		r.NoAuth = *wire.NoAuthSnake
	}
	return nil
}

type ToolsListing struct {
	Connector      string    `json:"connector"`
	ToolkitVersion string    `json:"toolkit_version"`
	ETag           string    `json:"etag"`
	FetchedAt      float64   `json:"fetched_at"`
	Source         string    `json:"source"`
	Stale          bool      `json:"stale"`
	Tools          []ToolRow `json:"tools"`
}

type Account struct {
	ConnectionID string  `json:"connection_id"`
	Connector    string  `json:"connector"`
	Status       string  `json:"status"`
	StatusReason *string `json:"status_reason"`
	Label        string  `json:"label"`
	Alias        *string `json:"alias"`
	Active       bool    `json:"active"`
	Disabled     bool    `json:"disabled"`
	CreatedAt    string  `json:"created_at"`
	UpdatedAt    string  `json:"updated_at"`
}

func (a *Account) UnmarshalJSON(data []byte) error {
	var wire struct {
		ConnectionID   string  `json:"connectionId"`
		ConnectionIDS  string  `json:"connection_id"`
		Connector      string  `json:"connector"`
		Status         string  `json:"status"`
		StatusReason   *string `json:"statusReason"`
		StatusReasonS  *string `json:"status_reason"`
		Label          string  `json:"label"`
		Alias          *string `json:"alias"`
		Active         bool    `json:"active"`
		Disabled       bool    `json:"disabled"`
		CreatedAt      string  `json:"createdAt"`
		CreatedAtSnake string  `json:"created_at"`
		UpdatedAt      string  `json:"updatedAt"`
		UpdatedAtSnake string  `json:"updated_at"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*a = Account{
		ConnectionID: firstString(wire.ConnectionID, wire.ConnectionIDS), Connector: wire.Connector,
		Status: wire.Status, StatusReason: wire.StatusReason, Label: wire.Label,
		Alias: wire.Alias, Active: wire.Active, Disabled: wire.Disabled,
		CreatedAt: firstString(wire.CreatedAt, wire.CreatedAtSnake), UpdatedAt: firstString(wire.UpdatedAt, wire.UpdatedAtSnake),
	}
	if a.StatusReason == nil {
		a.StatusReason = wire.StatusReasonS
	}
	return nil
}

func firstString(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

type RemovedAccount struct {
	ConnectionID string `json:"connection_id"`
	Connector    string `json:"connector"`
	Status       string `json:"status"`
}

func (a *RemovedAccount) UnmarshalJSON(data []byte) error {
	var wire struct {
		ConnectionID  string `json:"connectionId"`
		ConnectionIDS string `json:"connection_id"`
		Connector     string `json:"connector"`
		Status        string `json:"status"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*a = RemovedAccount{ConnectionID: firstString(wire.ConnectionID, wire.ConnectionIDS), Connector: wire.Connector, Status: wire.Status}
	return nil
}

type ConnectionResult struct {
	Connector    string `json:"connector"`
	Status       string `json:"status"`
	ConnectURL   string `json:"connectUrl"`
	ConnectionID string `json:"connectionId"`
	Alias        string `json:"alias"`
	Instruction  string `json:"instruction"`
	StatusReason string `json:"statusReason"`
	Reinitiated  bool   `json:"reinitiated"`
}

type ConnectionReply struct {
	Results []ConnectionResult `json:"results"`
}

type PolicyLayer struct {
	Kind     string         `json:"kind"`
	Revision string         `json:"revision"`
	Body     map[string]any `json:"body"`
}

type Policy struct {
	Layers    []PolicyLayer  `json:"layers"`
	Effective map[string]any `json:"effective"`
}

func decode(data []byte, out any) error {
	if len(strings.TrimSpace(string(data))) == 0 || json.Unmarshal(data, out) != nil {
		return ErrInvalid
	}
	return nil
}

func validAccount(a Account) bool {
	return a.ConnectionID != "" && a.ConnectionID != "." && a.ConnectionID != ".." && a.Connector != "" && a.Status != "" && a.Label != ""
}

func (c *Client) Catalog(public bool) ([]CatalogRow, error) {
	path := "/api/v1/connectors/catalog"
	if public {
		path += "/public"
	}
	var doc struct{ Connectors []CatalogRow }
	if err := c.request("GET", c.Portal+path, nil, &doc, public); err != nil {
		return nil, err
	}
	if doc.Connectors == nil {
		return nil, ErrInvalid
	}
	for _, row := range doc.Connectors {
		if !SlugRe.MatchString(row.Slug) || row.Name == "" || row.Description == "" || row.Category == "" {
			return nil, ErrInvalid
		}
	}
	return doc.Connectors, nil
}

func (c *Client) Accounts() ([]Account, error) {
	var doc struct{ Accounts []Account }
	if err := c.request("GET", c.Portal+"/api/v1/connectors/accounts", nil, &doc, false); err != nil {
		return nil, err
	}
	if doc.Accounts == nil {
		return nil, ErrInvalid
	}
	for _, row := range doc.Accounts {
		if !validAccount(row) {
			return nil, ErrInvalid
		}
	}
	return doc.Accounts, nil
}

func (c *Client) RenameAccount(id, alias string) (Account, error) {
	var row Account
	if err := c.request("PATCH", c.Portal+"/api/v1/connectors/accounts/"+pathEscape(id), map[string]string{"alias": alias}, &row, false); err != nil {
		return Account{}, err
	}
	if !validAccount(row) || row.ConnectionID != id || (row.Alias == nil || *row.Alias != alias) {
		return Account{}, ErrInvalid
	}
	return row, nil
}

func (c *Client) RemoveAccount(id string) (RemovedAccount, error) {
	var row RemovedAccount
	if err := c.request("DELETE", c.Portal+"/api/v1/connectors/accounts/"+pathEscape(id), nil, &row, false); err != nil {
		return RemovedAccount{}, err
	}
	if row.ConnectionID != id || row.Connector == "" || row.Status != "removed" {
		return RemovedAccount{}, ErrInvalid
	}
	return row, nil
}

func pathEscape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func (c *Client) ListConnectors() ([]ConnectorRow, error) {
	rows := []ConnectorRow{}
	cursor := ""
	for page := 0; page < 20; page++ {
		endpoint := c.Gateway + "/v1/connectors?limit=50"
		if cursor != "" {
			endpoint += "&cursor=" + queryEscape(cursor)
		}
		var doc struct {
			Items      []ConnectorRow `json:"items"`
			NextCursor string         `json:"nextCursor"`
		}
		if err := c.request("GET", endpoint, nil, &doc, false); err != nil {
			return nil, err
		}
		if doc.Items == nil {
			return nil, ErrInvalid
		}
		for _, row := range doc.Items {
			if !SlugRe.MatchString(row.Connector) {
				return nil, ErrInvalid
			}
			if row.GatewayDisabledTools == nil {
				row.GatewayDisabledTools = []string{}
			}
			rows = append(rows, row)
		}
		cursor = doc.NextCursor
		if cursor == "" {
			return rows, nil
		}
	}
	return nil, ErrInvalid
}

func queryEscape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func (c *Client) StartConnections(op string, names []string, reconnect bool, alias, connectionID string) (ConnectionReply, error) {
	body := map[string]any{"connectors": names, "reinitiate": reconnect, "initiator": "desktop_page", "returnTo": "hermes-desktop", "op": op}
	if connectionID != "" {
		body["connectionId"] = connectionID
	} else if alias != "" {
		body["alias"] = alias
	}
	var out ConnectionReply
	if err := c.request("POST", c.Gateway+"/v1/connectors/connections", body, &out, false); err != nil {
		return ConnectionReply{}, err
	}
	if out.Results == nil {
		return ConnectionReply{}, ErrInvalid
	}
	return out, nil
}

func (c *Client) AccountStatus(id string) (Account, error) {
	var row Account
	if err := c.request("GET", c.Gateway+"/v1/connectors/accounts/"+pathEscape(id), nil, &row, false); err != nil {
		return Account{}, err
	}
	if !validAccount(row) || row.ConnectionID != id {
		return Account{}, ErrInvalid
	}
	return row, nil
}

func (c *Client) Policy() (Policy, error) {
	var doc Policy
	if err := c.request("GET", c.Portal+"/api/v1/connectors/policy", nil, &doc, false); err != nil {
		return Policy{}, err
	}
	if doc.Layers == nil || doc.Effective == nil {
		return Policy{}, ErrInvalid
	}
	for i := range doc.Layers {
		if doc.Layers[i].Kind != "org" && doc.Layers[i].Kind != "role" && doc.Layers[i].Kind != "member" {
			return Policy{}, ErrInvalid
		}
		doc.Layers[i].Body = policyBody(doc.Layers[i].Body)
	}
	if doc.Effective["mode"] == nil {
		return Policy{}, ErrInvalid
	}
	doc.Effective = policyEffective(doc.Effective)
	return doc, nil
}

func (c *Client) SetPolicy(body map[string]any) (map[string]any, error) {
	var doc struct {
		Revision  string         `json:"revision"`
		Effective map[string]any `json:"effective"`
	}
	if err := c.request("PUT", c.Portal+"/api/v1/connectors/policy", body, &doc, false); err != nil {
		return nil, err
	}
	if doc.Revision == "" || doc.Effective == nil || doc.Effective["mode"] == nil {
		return nil, ErrInvalid
	}
	doc.Effective = policyEffective(doc.Effective)
	return map[string]any{"revision": doc.Revision, "effective": doc.Effective}, nil
}
