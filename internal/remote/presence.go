package remote

import (
	"sort"
	"sync"
	"time"
)

// Presence answers "who is on this endpoint right now".
//
// Two technicians connecting to the same machine at once is allowed — one may
// be watching while the other works, and blocking it would break legitimate
// hand-offs. What is not acceptable is each of them believing they are alone:
// that is how two people fight over the same mouse, or how one closes a window
// the other was reading. So the connection is never refused, only announced.
//
// The one exception is the same operator twice on the same screen. That is
// never a hand-off: it is a forgotten tab, and its mouse and keyboard fight the
// tab the operator is actually using while the endpoint captures the screen
// twice. JoinExclusive refuses it; the console offers to move the session.
//
// The registry is in memory on purpose. It describes live attachments, and a
// row that outlives the process it describes would be a lie — a server restart
// drops every relay connection with it.
const (
	preApprovedTTL      = 15 * time.Minute
	maxPreApprovedItems = 4096
)

type Presence struct {
	mu          sync.Mutex
	viewers     map[string]map[string]Viewer // agent id -> session id -> viewer
	preApproved map[string]time.Time         // agentID + "\x00" + sessionID -> expiry
}

// Viewer is one attached operator. Kind mirrors the session's provider, so the
// console can say "file transfer" rather than implying somebody is watching the
// screen.
type Viewer struct {
	SessionID       string    `json:"session_id"`
	AgentID         string    `json:"agent_id"`
	User            string    `json:"user"`
	Kind            string    `json:"kind"`
	Since           time.Time `json:"since"`
	E2E             bool      `json:"-"`
	PendingApproval bool      `json:"pending_approval,omitempty"`
}

func NewPresence() *Presence {
	return &Presence{
		viewers:     map[string]map[string]Viewer{},
		preApproved: map[string]time.Time{},
	}
}

func preApprovedKey(agentID, sessionID string) string {
	return agentID + "\x00" + sessionID
}

func (p *Presence) prunePreApprovedLocked(now time.Time) {
	if len(p.preApproved) == 0 {
		return
	}
	for k, exp := range p.preApproved {
		if now.After(exp) {
			delete(p.preApproved, k)
		}
	}
}

// Join records an attachment and returns the function that removes it. The
// caller defers that function, so a panic or a dropped socket cannot leave a
// ghost behind claiming somebody is connected.
func (p *Presence) Join(v Viewer) func() {
	leave, _ := p.join(v, false)
	return leave
}

// JoinExclusive is Join for a session one operator may hold only once per
// endpoint: when the same user already has a session of the same kind on it,
// nothing is recorded and that session is returned instead. Checking and
// recording under one lock is the point — two tabs connecting at the same
// moment cannot both get in.
func (p *Presence) JoinExclusive(v Viewer) (func(), *Viewer) {
	return p.join(v, true)
}

func (p *Presence) join(v Viewer, exclusive bool) (func(), *Viewer) {
	if p == nil || v.AgentID == "" || v.SessionID == "" {
		return func() {}, nil
	}
	if v.Since.IsZero() {
		v.Since = time.Now().UTC()
	}
	p.mu.Lock()
	if exclusive {
		for _, other := range p.viewers[v.AgentID] {
			if other.SessionID != v.SessionID && other.User == v.User && other.Kind == v.Kind {
				p.mu.Unlock()
				return func() {}, &other
			}
		}
	}
	if p.viewers[v.AgentID] == nil {
		p.viewers[v.AgentID] = map[string]Viewer{}
	}
	now := time.Now().UTC()
	p.prunePreApprovedLocked(now)
	if v.PendingApproval && p.preApproved != nil {
		k := preApprovedKey(v.AgentID, v.SessionID)
		if exp, ok := p.preApproved[k]; ok {
			delete(p.preApproved, k)
			if !now.After(exp) {
				v.PendingApproval = false
			}
		}
	}
	p.viewers[v.AgentID][v.SessionID] = v
	p.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			sessions := p.viewers[v.AgentID]
			if sessions == nil {
				return
			}
			delete(sessions, v.SessionID)
			if len(sessions) == 0 {
				delete(p.viewers, v.AgentID)
			}
		})
	}, nil
}

// ForUser lists one operator's attachments of one kind to one endpoint.
func (p *Presence) ForUser(agentID, user, kind string) []Viewer {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []Viewer{}
	for _, v := range sorted(p.viewers[agentID]) {
		if v.User == user && v.Kind == kind {
			out = append(out, v)
		}
	}
	return out
}

// ForUserApproved lists one operator's attachments of one kind to one endpoint
// that are no longer waiting for end-user remote access approval.
func (p *Presence) ForUserApproved(agentID, user, kind string) []Viewer {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []Viewer{}
	for _, v := range sorted(p.viewers[agentID]) {
		if v.User == user && v.Kind == kind && !v.PendingApproval {
			out = append(out, v)
		}
	}
	return out
}

// MarkApproved clears PendingApproval on a live viewer session once the
// authenticated endpoint agent reports that the end user clicked Allow. If
// consent arrives before the viewer upgrades /ws/remote and joins presence, a
// bounded short-TTL pre-approval marker is recorded so join() clears it
// atomically rather than trapping PendingApproval=true for the session lifetime.
func (p *Presence) MarkApproved(agentID, sessionID string) bool {
	if p == nil || agentID == "" || sessionID == "" {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now().UTC()
	p.prunePreApprovedLocked(now)
	if sessions := p.viewers[agentID]; sessions != nil {
		if v, ok := sessions[sessionID]; ok {
			v.PendingApproval = false
			sessions[sessionID] = v
			return true
		}
	}
	if p.preApproved == nil {
		p.preApproved = map[string]time.Time{}
	}
	if len(p.preApproved) >= maxPreApprovedItems {
		// Evict oldest entry if cap is reached so memory remains bounded.
		var oldestKey string
		var oldestExp time.Time
		for k, exp := range p.preApproved {
			if oldestKey == "" || exp.Before(oldestExp) {
				oldestKey, oldestExp = k, exp
			}
		}
		if oldestKey != "" {
			delete(p.preApproved, oldestKey)
		}
	}
	p.preApproved[preApprovedKey(agentID, sessionID)] = now.Add(preApprovedTTL)
	return true
}

// Session returns the viewer attached to one session of an endpoint.
func (p *Presence) Session(agentID, sessionID string) (Viewer, bool) {
	if p == nil {
		return Viewer{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	v, ok := p.viewers[agentID][sessionID]
	return v, ok
}

// Remove forgets a session now, before its socket's own cleanup runs. A
// replaced session is closed asynchronously; without this the session that
// replaced it would find it still attached and be refused.
func (p *Presence) Remove(agentID, sessionID string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if sessions := p.viewers[agentID]; sessions != nil {
		delete(sessions, sessionID)
		if len(sessions) == 0 {
			delete(p.viewers, agentID)
		}
	}
}

// ForAgent lists who is attached to one endpoint, oldest first — the order a
// hand-off reads in: whoever was there first is at the top.
func (p *Presence) ForAgent(agentID string) []Viewer {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return sorted(p.viewers[agentID])
}

// All lists every attachment, for the fleet view.
func (p *Presence) All() []Viewer {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []Viewer{}
	for _, sessions := range p.viewers {
		out = append(out, sorted(sessions)...)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].AgentID != out[j].AgentID {
			return out[i].AgentID < out[j].AgentID
		}
		return out[i].Since.Before(out[j].Since)
	})
	return out
}

func sorted(sessions map[string]Viewer) []Viewer {
	out := make([]Viewer, 0, len(sessions))
	for _, v := range sessions {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Since.Before(out[j].Since) })
	return out
}
