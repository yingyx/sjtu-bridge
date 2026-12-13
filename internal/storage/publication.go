package storage

import (
	"maps"
	"time"

	"github.com/yingyx/sjtu-bridge/contracts"
)

// Publication binds an adapter response to the same permissions throughout
// formatting, including time spent assembling multiple pages or sources.
// Remember inactive generations too: a grant created then revoked while a
// response was buffered must not look like an unchanged empty scope.
type Publication struct {
	app      uint64
	grants   map[string]grantVersion
	includes func(capability string) bool
}

type grantVersion struct {
	grant, credential uint64
	credentialID      string
	available         bool
}

func (s *Store) BeginPublication(token string, includes func(string) bool) (Publication, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, err := s.authenticate(token)
	if err != nil {
		return Publication{}, err
	}
	p := Publication{a.Generation, make(map[string]grantVersion), includes}
	now := time.Now()
	for _, g := range s.state.Grants {
		if g.ClientID != a.ID || (includes != nil && !includes(g.Capability)) {
			continue
		}
		c := s.state.Credentials[g.CredentialID]
		live := g.Active && c.Active && !s.denied["grant:"+g.ID] && !s.denied["credential:"+g.CredentialID] && now.Before(g.Expires) && (c.Expires == nil || now.Before(*c.Expires))
		p.grants[g.ID] = grantVersion{g.Generation, c.Generation, g.CredentialID, live}
	}
	return p, nil
}

// Publish reuses discovery's ordered revocation fences. Never hold the global
// store lock while an adapter is writing a response.
func (p Publication) Publish(s *Store, token string, send func() error) error {
	check := func() error {
		cur, err := s.BeginPublication(token, p.includes)
		if err != nil {
			return err
		}
		if cur.app != p.app || !maps.Equal(cur.grants, p.grants) {
			return contracts.Fail("PERMISSION_DENIED", "Authorization changed before publication")
		}
		return send()
	}
	if len(p.grants) == 0 {
		return s.PublishApplication(token, check)
	}
	return s.withGrantFences(token, p.includes, func([]Grant) error { return check() })
}
