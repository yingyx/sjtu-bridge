package storage

import (
	"sort"
	"sync"

	"github.com/yingyx/sjtu-bridge/contracts"
)

// ApplicationID authenticates an application without expanding every grant.
// It authorizes neither business data nor publication.
func (s *Store) ApplicationID(token string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, err := s.authenticate(token)
	return a.ID, err
}

// PublishApplication fences connected public results against app revocation.
// A grant change must not stall an unrelated public result.
func (s *Store) PublishApplication(token string, send func() error) error {
	s.mu.RLock()
	a, err := s.authenticate(token)
	fence := s.fences["app:"+a.ID]
	s.mu.RUnlock()
	if err != nil {
		return err
	}
	if fence == nil {
		return contracts.Fail("CLIENT_UNAUTHORIZED", "Application is unavailable")
	}
	fence.RLock()
	defer fence.RUnlock()
	s.mu.RLock()
	current, err := s.authenticate(token)
	s.mu.RUnlock()
	if err != nil || current.ID != a.ID || current.Generation != a.Generation {
		return contracts.Fail("CLIENT_UNAUTHORIZED", "Application changed before publication")
	}
	return send()
}

const MaxAppGrants = 128
const MaxGrants = 1024

// GrantFor selects one exact application/capability pair. A duplicate is
// invalid, including inactive records; update the existing ID instead.
func (s State) GrantFor(app, capability string) (Grant, bool) {
	var selected Grant
	for _, g := range s.Grants {
		if g.ClientID == app && g.Capability == capability {
			if selected.ID != "" {
				return Grant{}, false
			}
			selected = g
		}
	}
	return selected, selected.ID != ""
}

func lockReadFences(fences map[string]*sync.RWMutex) func() {
	ids := make([]string, 0, len(fences))
	for id, fence := range fences {
		if fence != nil {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		fences[id].RLock()
	}
	return func() {
		for i := len(ids) - 1; i >= 0; i-- {
			fences[ids[i]].RUnlock()
		}
	}
}

// FenceCredentials locks a deduplicated credential set in discovery's order.
// Owner imports may both depend on a source and replace an older credential.
func (s *Store) FenceCredentials(ids ...string) func() {
	s.mu.RLock()
	fences := map[string]*sync.RWMutex{}
	for _, id := range ids {
		if fence := s.fences["credential:"+id]; fence != nil {
			fences[id] = fence
		}
	}
	s.mu.RUnlock()
	ordered := make([]string, 0, len(fences))
	for id := range fences {
		ordered = append(ordered, id)
	}
	sort.Strings(ordered)
	for _, id := range ordered {
		fences[id].Lock()
	}
	return func() {
		for i := len(ordered) - 1; i >= 0; i-- {
			fences[ordered[i]].Unlock()
		}
	}
}
