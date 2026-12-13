package broker

import (
	"context"
	"path/filepath"
	"regexp"
	"time"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/auth"
	"github.com/yingyx/sjtu-bridge/internal/domain"
	"github.com/yingyx/sjtu-bridge/internal/local"
	"github.com/yingyx/sjtu-bridge/internal/storage"
)

type AdminRequest struct {
	StatusView         string   `json:"status_view,omitempty"`
	StatusOffset       int      `json:"status_offset,omitempty"`
	StatusRevision     uint64   `json:"status_revision,omitempty"`
	Capability         string   `json:"capability,omitempty"`
	Resources          []string `json:"resource_refs,omitempty"`
	Action             string   `json:"action"`
	ClientID           string   `json:"client_id,omitempty"`
	GrantID            string   `json:"grant_id,omitempty"`
	Provider           string   `json:"provider,omitempty"`
	Secret             []byte   `json:"secret,omitempty"`
	Label              string   `json:"label,omitempty"`
	ExpectedAccount    string   `json:"expected_account,omitempty"`
	CredentialID       string   `json:"credential_id,omitempty"`
	SourceCredentialID string   `json:"source_credential_id,omitempty"`
	AccountRef         string   `json:"account_ref,omitempty"`
	Courses            []string `json:"course_refs,omitempty"`
	View               string   `json:"view,omitempty"`
	Limit              int      `json:"limit,omitempty"`
	Days               int      `json:"days,omitempty"`
	Path               string   `json:"path,omitempty"`
}

var name = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

// Carries the exact source generation to the owner HTTP publication boundary.
// This internal result is never marshaled directly or exposed as an API type.
type sourceVerification struct {
	account string
	source  storage.Credential
}

type courseSelection struct {
	credential storage.Credential
	courses    []domain.CanvasCourse
}

type resourceVerification struct {
	account, resource string
	source            storage.Credential
}

func lifetime(days int) (time.Time, error) {
	if days == 0 {
		days = 30
	}
	if days < 1 || days > 30 {
		return time.Time{}, contracts.Fail("INVALID_ARGUMENT", "Lifetime must be 1-30 days")
	}
	return time.Now().Add(time.Duration(days) * 24 * time.Hour), nil
}
func (b *Broker) changed(action string, q AdminRequest, err error) error {
	if err != nil {
		return err
	}
	s := b.Store.Snapshot()
	var g storage.Grant
	var clientID, account string
	// Ignore incidental owner request fields. Only the affected object in
	// the committed state may identify a change in the audit log.
	switch action {
	case "grant", "grant_revoke":
		g = s.Grants[q.GrantID]
		clientID, account = g.ClientID, g.AccountRef
	case "app_create", "app_rotate", "app_revoke":
		clientID = s.Apps[q.ClientID].ID
	case "credential_import", "credential_remove":
		account = s.Credentials[q.CredentialID].AccountRef
	}
	if e := b.Engine.Audit.Write(storage.AuditEvent{ClientID: s.Apps[clientID].ID, GrantID: g.ID, GrantGeneration: g.Generation, AccountRef: account, Capability: g.Capability, View: g.View, Decision: action, Code: "OK", Revision: s.Revision}); e != nil {
		return contracts.Fail("AUDIT_UNAVAILABLE", "State committed; audit unavailable")
	}
	return nil
}
func (b *Broker) Manage(ctx context.Context, q AdminRequest) (any, error) {
	return b.manage(ctx, q)
}
func (b *Broker) manage(ctx context.Context, q AdminRequest) (any, error) {
	// This method is internal; HTTP authenticates the distinct owner secret first.
	if q.SourceCredentialID != "" && q.Action != "verify" && q.Action != "import" {
		return nil, contracts.Fail("INVALID_ARGUMENT", "Credential reuse is only available for owner verification and import")
	}
	s := b.Store.Snapshot()
	switch q.Action {
	case "status_page":
		return buildStatusPage(s, q, time.Now())
	case "resources":
		c := s.Credentials[q.CredentialID]
		if c.Provider == "shuiyuan" && len(q.Secret) == 0 {
			return b.shuiyuanResources(ctx, c)
		}
		if c.Provider != "electric" || b.Engine.CampusProviders[c.Provider] == nil || len(q.Secret) != 0 {
			return nil, contracts.Fail("UNSUPPORTED", "Bound resource discovery requires a saved electricity credential")
		}
		if e := b.Store.CheckSourceCredential(c); e != nil {
			return nil, e
		}
		provider, ok := b.Engine.CampusProviders[c.Provider].(domain.CampusBinding)
		if !ok {
			return nil, contracts.Fail("UNSUPPORTED", "Bound resource discovery is unavailable")
		}
		account, resource := "", ""
		e := b.Engine.Do(ctx, func(ctx context.Context) error {
			secret, e := b.Store.SourceCredentialSecret(c)
			if e != nil {
				return e
			}
			defer clear(secret)
			account, resource, e = provider.Binding(ctx, secret)
			return e
		})
		if e != nil {
			return nil, e
		}
		if account != c.AccountRef || !contracts.ValidCampusResource(contracts.ElectricityBalanceCapability, resource) {
			return nil, contracts.Fail("PERMISSION_DENIED", "Saved electricity account or bound room changed")
		}
		if e = b.Store.CheckSourceCredential(c); e != nil {
			return nil, e
		}
		return resourceVerification{account: account, resource: resource, source: c}, nil
	case "verify", "import":
		if q.Action == "import" && len(s.Credentials) >= 256 {
			return nil, contracts.Fail("RATE_LIMITED", "Credential record capacity reached")
		}
		if q.Provider == "jaccount" {
			return nil, contracts.Fail("NOT_READY", "JAAuthCookie has no verified stable identity; persistent import is disabled")
		}
		if q.Provider != "canvas" && b.Engine.CampusProviders[q.Provider] == nil {
			return nil, contracts.Fail("UNSUPPORTED", "Credential provider is not ready")
		}
		kind, known := contracts.CredentialKind(q.Provider)
		if !known {
			return nil, contracts.Fail("UNSUPPORTED", "Credential kind is not registered")
		}
		normalizer := q.Provider
		if kind == "JAAuthCookie" {
			normalizer = "jaccount"
		}
		var secret []byte
		var e error
		source := storage.Credential{}
		if q.SourceCredentialID != "" {
			source = s.Credentials[q.SourceCredentialID]
			if len(q.Secret) != 0 || !source.Active || source.Kind != "JAAuthCookie" || source.Provider == q.Provider || kind != "JAAuthCookie" || b.Engine.CampusProviders[source.Provider] == nil {
				return nil, contracts.Fail("PERMISSION_DENIED", "Active credential from another supported campus portal required")
			}
			if e = b.Store.CheckSourceCredential(source); e != nil {
				return nil, e
			}
		} else if kind != "JAAuthCookie" {
			secret, e = auth.Normalize(normalizer, q.Secret)
		} else {
			secret, e = auth.NormalizeCampusCredential(q.Secret)
		}
		if e != nil {
			return nil, e
		}
		defer func() { clear(secret) }()
		account := ""
		e = b.Engine.Do(ctx, func(ctx context.Context) error {
			var e error
			if source.ID != "" {
				stored, err := b.Store.SourceCredentialSecret(source)
				if err != nil {
					return err
				}
				defer clear(stored)
				secret, e = auth.NormalizeCampusCredential(stored)
				if e != nil {
					return e
				}
			}
			if q.Provider == "canvas" {
				account, e = b.Engine.Provider.Identity(ctx, secret)
			} else {
				account, e = b.Engine.CampusProviders[q.Provider].Identity(ctx, secret)
			}
			return e
		})
		if e != nil {
			return nil, e
		}
		sourceActive := func(state storage.State) bool {
			if source.ID == "" {
				return true
			}
			current := state.Credentials[source.ID]
			return current.Active && current.Generation == source.Generation && current.Provider == source.Provider && current.Kind == source.Kind && current.AccountRef == source.AccountRef && (current.Expires == nil || time.Now().Before(*current.Expires))
		}
		if source.ID != "" {
			if e = b.Store.CheckSourceCredential(source); e != nil {
				return nil, e
			}
		}
		if !sourceActive(b.Store.Snapshot()) {
			return nil, contracts.Fail("AUTH_REQUIRED", "Source credential changed during verification")
		}
		if q.Action == "verify" {
			if source.ID != "" {
				return sourceVerification{account: account, source: source}, nil
			}
			return map[string]string{"account_ref": account}, nil
		}
		b.adminMu.Lock()
		defer b.adminMu.Unlock()
		if source.ID != "" {
			if e = b.Store.CheckSourceCredential(source); e != nil {
				return nil, e
			}
		}
		s = b.Store.Snapshot()
		if !sourceActive(s) {
			return nil, contracts.Fail("AUTH_REQUIRED", "Source credential changed during import")
		}
		if len(s.Credentials) >= 256 {
			return nil, contracts.Fail("RATE_LIMITED", "Credential record capacity reached")
		}
		if !name.MatchString(q.Label) || q.ExpectedAccount != account {
			return nil, contracts.Fail("PERMISSION_DENIED", "Confirmed account does not match verified portal identity")
		}
		old := storage.Credential{}
		for _, c := range s.Credentials {
			if c.Active && c.Label == q.Label && c.Provider == q.Provider {
				if c.AccountRef != account {
					return nil, contracts.Fail("PERMISSION_DENIED", "Existing account binding does not match")
				}
				old = c
			}
		}
		c := storage.Credential{ID: local.Random(), Provider: q.Provider, Kind: kind, AccountRef: account, Label: q.Label, Generation: 1, Active: true}
		if source.ID != "" {
			c.Expires = source.Expires
		}
		if e = b.Store.Encrypt(c, secret); e != nil {
			return nil, e
		}
		unlock := b.Store.FenceCredentials(source.ID, old.ID)
		defer unlock()
		if source.ID != "" {
			if e = b.Store.CheckSourceCredential(source); e != nil {
				return nil, e
			}
		}
		e = b.Store.Update([]string{"credential:" + old.ID}, func(s *storage.State) error {
			if !sourceActive(*s) {
				return contracts.Fail("AUTH_REQUIRED", "Source credential changed during import")
			}
			if old.ID != "" {
				v := s.Credentials[old.ID]
				v.Active = false
				v.Generation++
				s.Credentials[old.ID] = v
				for id, g := range s.Grants {
					if g.CredentialID == old.ID {
						g.Active = false
						g.Generation++
						s.Grants[id] = g
					}
				}
			}
			s.Credentials[c.ID] = c
			return nil
		})
		if old.ID != "" {
			b.Engine.Invalidate("", old.ID)
			if e == nil {
				b.Store.Erase(old.ID)
			}
		}
		q.CredentialID = c.ID
		if e = b.changed("credential_import", q, e); e != nil {
			return nil, e
		}
		return c, nil
	case "courses":
		c := s.Credentials[q.CredentialID]
		if !c.Active || c.Provider != "canvas" {
			return nil, contracts.Fail("AUTH_REQUIRED", "Active credential required")
		}
		var courses []domain.CanvasCourse
		e := b.Engine.Do(ctx, func(ctx context.Context) error {
			v, e := b.Store.CheckedCredentialSecret(c)
			if e != nil {
				return e
			}
			defer clear(v)
			courses, e = b.Engine.Provider.Courses(ctx, v, c.AccountRef)
			return e
		})
		return courseSelection{credential: c, courses: courses}, e
	case "app_create", "app_rotate":
		b.adminMu.Lock()
		defer b.adminMu.Unlock()
		s = b.Store.Snapshot()
		if !name.MatchString(q.ClientID) || (q.Action == "app_create" && len(s.Apps) >= 256) {
			return nil, contracts.Fail("INVALID_ARGUMENT", "Invalid app identifier or application capacity reached")
		}
		old, exists := s.Apps[q.ClientID]
		if (q.Action == "app_create" && exists) || (q.Action == "app_rotate" && !exists) {
			return nil, contracts.Fail("INVALID_ARGUMENT", "Use create for a new app, rotate for an existing app")
		}
		expires, e := lifetime(q.Days)
		if e != nil {
			return nil, e
		}
		if !filepath.IsAbs(q.Path) || local.Check(filepath.Dir(q.Path)) != nil {
			return nil, contracts.Fail("INVALID_ARGUMENT", "Delivery requires an absolute path in a private directory")
		}
		token := local.Random()
		a := storage.App{ID: q.ClientID, TokenHash: storage.Hash(token), Generation: old.Generation + 1, Active: true, Expires: expires}
		unlock := b.Store.Fence("app", q.ClientID)
		defer unlock()
		e = b.Store.Update([]string{"app:" + q.ClientID}, func(s *storage.State) error {
			s.Apps[a.ID] = a
			for id, g := range s.Grants {
				if g.ClientID == a.ID {
					g.Active = false
					g.Generation++
					s.Grants[id] = g
				}
			}
			return nil
		})
		b.Engine.Invalidate(q.ClientID, "")
		if e = b.changed(q.Action, q, e); e != nil {
			return nil, e
		}
		if e = local.WriteNew(q.Path, storage.EncodeConnection(b.Endpoint, token)); e != nil {
			return nil, contracts.Fail("STORAGE_UNAVAILABLE", "Token committed but file delivery failed; rotate to a fresh path")
		}
		return map[string]any{"client_id": a.ID, "connection_file": q.Path, "expires": a.Expires}, nil
	case "grant":
		canvasRules, canvasRead := contracts.CanvasRules(q.Capability)
		if q.Capability != "" && q.Capability != contracts.AssignmentsCapability && !canvasRead {
			return b.grantCampus(ctx, q, s)
		}
		if len(q.Resources) != 0 {
			return nil, contracts.Fail("INVALID_ARGUMENT", "Canvas grants use course_refs only")
		}
		a := s.Apps[q.ClientID]
		c := s.Credentials[q.CredentialID]
		if !a.Active || !time.Now().Before(a.Expires) || !c.Active || c.Provider != "canvas" || q.AccountRef != c.AccountRef {
			return nil, contracts.Fail("PERMISSION_DENIED", "Active app and matching credential required")
		}
		validView := q.View == "summary_v1" || q.View == "deadlines_v1"
		if canvasRead {
			validView = canvasRules.ValidGrant(q.View, q.Limit, q.Courses)
		}
		if !validView || q.Limit < 1 || q.Limit > 100 || len(q.Courses) < 1 || len(q.Courses) > 100 {
			return nil, contracts.Fail("INVALID_ARGUMENT", "Choose courses, a fixed view and limit 1-100")
		}
		// Verify selectable courses rather than trusting owner-supplied identifiers.
		v, e := b.manage(ctx, AdminRequest{Action: "courses", CredentialID: c.ID})
		if e != nil {
			return nil, e
		}
		allowed := map[string]bool{}
		for _, r := range v.(courseSelection).courses {
			allowed[r.Ref] = true
		}
		seen := map[string]bool{}
		for _, r := range q.Courses {
			if !allowed[r] || seen[r] {
				return nil, contracts.Fail("PERMISSION_DENIED", "Course is not in the verified account selection")
			}
			seen[r] = true
		}
		expires, e := lifetime(q.Days)
		if e != nil {
			return nil, e
		}
		if expires.After(a.Expires) {
			expires = a.Expires
		}
		g := storage.Grant{ClientID: a.ID, Capability: contracts.AssignmentsCapability, Version: "1", AccountRef: c.AccountRef, CredentialID: c.ID, Courses: append([]string(nil), q.Courses...), View: q.View, Limit: q.Limit, Active: true, Expires: expires}
		if canvasRead {
			g.Capability = q.Capability
		}
		return b.saveGrant(q, s, g)
	case "app_revoke", "grant_revoke", "credential_remove":
		b.adminMu.Lock()
		defer b.adminMu.Unlock()
		kind, id := "app", q.ClientID
		var grantGeneration uint64
		if q.Action == "credential_remove" {
			kind, id = "credential", q.CredentialID
			if _, exists := b.Store.Snapshot().Credentials[id]; id == "" || !exists {
				return nil, contracts.Fail("INVALID_ARGUMENT", "Existing credential_id is required")
			}
		} else if q.Action == "grant_revoke" {
			kind, id = "grant", q.GrantID
			grant, exists := b.Store.Snapshot().Grants[id]
			if !exists || id == "" || (q.ClientID != "" && q.ClientID != grant.ClientID) {
				return nil, contracts.Fail("INVALID_ARGUMENT", "Matching grant_id is required")
			}
			grantGeneration = grant.Generation
		} else if _, exists := b.Store.Snapshot().Apps[id]; id == "" || !exists {
			return nil, contracts.Fail("INVALID_ARGUMENT", "Existing client_id is required")
		}
		unlock := b.Store.Fence(kind, id)
		defer unlock()
		e := b.Store.Update([]string{kind + ":" + id}, func(s *storage.State) error {
			switch q.Action {
			case "app_revoke":
				a, ok := s.Apps[id]
				if !ok {
					return contracts.Fail("INVALID_ARGUMENT", "Unknown app")
				}
				a.Active = false
				a.Generation++
				s.Apps[id] = a
				for grantID, g := range s.Grants {
					if g.ClientID == id {
						g.Active = false
						g.Generation++
						s.Grants[grantID] = g
					}
				}
			case "grant_revoke":
				g, ok := s.Grants[id]
				if !ok || id == "" || (q.ClientID != "" && q.ClientID != g.ClientID) {
					return contracts.Fail("INVALID_ARGUMENT", "Matching grant_id is required")
				}
				g.Active = false
				g.Generation++
				s.Grants[id] = g
			case "credential_remove":
				c, ok := s.Credentials[id]
				if !ok {
					return contracts.Fail("INVALID_ARGUMENT", "Unknown credential")
				}
				c.Active = false
				c.Generation++
				s.Credentials[id] = c
				for app, g := range s.Grants {
					if g.CredentialID == id {
						g.Active = false
						g.Generation++
						s.Grants[app] = g
					}
				}
			}
			return nil
		})
		if kind == "app" {
			b.Engine.Invalidate(id, "")
		} else if kind == "grant" {
			b.Engine.InvalidateGrant(id, grantGeneration)
		} else {
			b.Engine.Invalidate("", id)
			if e == nil {
				b.Store.Erase(id)
			}
		}
		if e = b.changed(q.Action, q, e); e != nil {
			return nil, e
		}
		return map[string]any{"status": "revoked", "revision": b.Store.Snapshot().Revision}, nil
	default:
		return nil, contracts.Fail("UNSUPPORTED", "Unknown owner action")
	}
}
