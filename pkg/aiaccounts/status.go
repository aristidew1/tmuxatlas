package aiaccounts

import (
	"sort"
	"sync"
	"time"
)

// Status runs the CLI's local login check for a profile.
func (s *Store) Status(p Profile) string {
	provider, ok := Providers[p.Provider]
	if !ok {
		return StatusUnknown
	}
	dir, err := s.Dir(p)
	if err != nil {
		return StatusUnknown
	}
	return provider.Status(s, dir, p)
}

// Connected is the launcher's own rule for offering or accepting a profile.
func (s *Store) Connected(p Profile) bool { return IsConnected(s.Status(p)) }

// Statuses checks profiles four at a time.
func (s *Store) Statuses(profiles []Profile) []string {
	out := make([]string, len(profiles))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, p := range profiles {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, p Profile) {
			defer wg.Done()
			defer func() { <-sem }()
			out[i] = s.Status(p)
		}(i, p)
	}
	wg.Wait()
	return out
}

// ConnectedPeople are the people with a connected profile for provider.
func (s *Store) ConnectedPeople(provider string) []string {
	profiles, _ := s.Profiles()
	var candidates []Profile
	for _, p := range profiles {
		if p.Provider == provider && p.Person != "" {
			candidates = append(candidates, p)
		}
	}
	states := s.Statuses(candidates)
	names := map[string]string{}
	for i, p := range candidates {
		if IsConnected(states[i]) {
			names[Fold(p.Person)] = p.Person
		}
	}
	return sortedValues(names)
}

// KnownPerson returns the canonical spelling of a person, among the people
// with a connected account for provider (or among everyone).
func (s *Store) KnownPerson(person, provider string) (string, error) {
	var people []string
	if provider != "" {
		people = s.ConnectedPeople(provider)
	} else {
		people = s.People("")
	}
	for _, p := range people {
		if Fold(p) == Fold(person) {
			return p, nil
		}
	}
	known := "aucune (voir ai assign)"
	if len(people) > 0 {
		known = joinComma(people)
	}
	suffix := ""
	if provider != "" {
		suffix = " avec un compte " + provider
	}
	return "", userErr("Personne inconnue%s. Personnes : %s.", suffix, known)
}

func joinComma(items []string) string {
	out := ""
	for i, it := range items {
		if i > 0 {
			out += ", "
		}
		out += it
	}
	return out
}

// AccountState is what TmuxAtlas shows for one profile.
type AccountState struct {
	Profile   Profile
	Status    string
	Connected bool
	CheckedAt time.Time
}

// StatusCache keeps login checks for a while: they start a CLI process.
type StatusCache struct {
	TTL   time.Duration
	Root  string
	Check func(*Store, Profile) string

	mu      sync.Mutex
	entries map[string]AccountState
}

// NewStatusCache checks the launcher data directory root.
func NewStatusCache(root string, ttl time.Duration) *StatusCache {
	return &StatusCache{TTL: ttl, Root: root}
}

func (c *StatusCache) store() *Store {
	root := c.Root
	if root == "" {
		root = DefaultRoot()
	}
	return ReadStore(root)
}

// Accounts lists every profile with a fresh enough status.
func (c *StatusCache) Accounts(force bool) ([]AccountState, error) {
	s := c.store()
	profiles, err := s.Profiles()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]AccountState{}
	}
	var stale []Profile
	for _, p := range profiles {
		e, ok := c.entries[p.ID]
		if force || !ok || now.Sub(e.CheckedAt) > c.TTL || e.Profile.Account != p.Account || e.Profile.Person != p.Person {
			stale = append(stale, p)
		}
	}
	c.mu.Unlock()
	if len(stale) > 0 {
		check := c.Check
		if check == nil {
			check = func(s *Store, p Profile) string { return s.Status(p) }
		}
		states := make([]string, len(stale))
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		for i, p := range stale {
			wg.Add(1)
			sem <- struct{}{}
			go func(i int, p Profile) {
				defer wg.Done()
				defer func() { <-sem }()
				states[i] = check(s, p)
			}(i, p)
		}
		wg.Wait()
		c.mu.Lock()
		for i, p := range stale {
			c.entries[p.ID] = AccountState{Profile: p, Status: states[i], Connected: IsConnected(states[i]), CheckedAt: now}
		}
		c.mu.Unlock()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]AccountState, 0, len(profiles))
	for _, p := range profiles {
		e := c.entries[p.ID]
		e.Profile = p
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Profile.Provider != out[j].Profile.Provider {
			return out[i].Profile.Provider < out[j].Profile.Provider
		}
		return Fold(out[i].Profile.Person) < Fold(out[j].Profile.Person)
	})
	return out, nil
}

// Invalidate forgets a profile's status (after a login, for example).
func (c *StatusCache) Invalidate(id string) {
	c.mu.Lock()
	delete(c.entries, id)
	c.mu.Unlock()
}

// Lookup returns the state of a person's profile for provider.
func (c *StatusCache) Lookup(provider, person string, force bool) (AccountState, bool, error) {
	states, err := c.Accounts(force)
	if err != nil {
		return AccountState{}, false, err
	}
	for _, st := range states {
		if st.Profile.Provider == provider && st.Profile.Person != "" && Fold(st.Profile.Person) == Fold(person) {
			return st, true, nil
		}
	}
	return AccountState{}, false, nil
}
