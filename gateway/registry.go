package main

import (
	cryptorand "crypto/rand"
	"encoding/hex"
	"math/rand/v2"
	"sync"
	"time"

	"tabgate/internal/tags"
)

const (
	heartbeatInterval  = 20 * time.Second
	heartbeatExpiry    = heartbeatInterval*2 + 5*time.Second
	leaseDuration      = 60 * time.Second
	leaseRenewInterval = 20 * time.Second
)

type agent struct {
	AgentID     string
	Tags        []string
	LastSeenAt  int64
	LeaseID     string
	activeCalls int
	session     *agentSession
}

type agentLease struct {
	LeaseID   string
	AgentID   string
	ExpiresAt int64
}

type agentRegistry struct {
	mu     sync.RWMutex
	agents map[string]*agent
	leases map[string]*agentLease
}

func newAgentRegistry() *agentRegistry {
	return &agentRegistry{
		agents: make(map[string]*agent),
		leases: make(map[string]*agentLease),
	}
}

func (r *agentRegistry) register(a *agent) *agent {
	r.mu.Lock()
	defer r.mu.Unlock()
	previous := r.agents[a.AgentID]
	if previous != nil && previous.LeaseID != "" {
		delete(r.leases, previous.LeaseID)
	}
	r.agents[a.AgentID] = a
	return previous
}

func (r *agentRegistry) touch(agentID string, session *agentSession) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if a := r.agents[agentID]; a != nil && a.session == session {
		a.LastSeenAt = time.Now().UnixMilli()
	}
}

func (r *agentRegistry) remove(agentID string, session *agentSession) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if a := r.agents[agentID]; a != nil && a.session == session {
		if a.LeaseID != "" {
			delete(r.leases, a.LeaseID)
		}
		delete(r.agents, agentID)
	}
}

func (r *agentRegistry) updateTags(agentID string, session *agentSession, values []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if a := r.agents[agentID]; a != nil && a.session == session {
		a.Tags = append([]string(nil), values...)
	}
}

func (r *agentRegistry) count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.agents)
}

func (r *agentRegistry) acquire(requiredTags []string) (*agentLease, error) {
	now := time.Now().UnixMilli()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.expireLeasesLocked(now)

	eligible := make([]*agent, 0)
	for _, a := range r.agents {
		if a.LeaseID == "" && tags.MatchAll(a.Tags, requiredTags) {
			eligible = append(eligible, a)
		}
	}
	if len(eligible) == 0 {
		return nil, errNoAgentAvailable
	}

	a := eligible[rand.IntN(len(eligible))]
	lease := &agentLease{
		LeaseID:   randomID(),
		AgentID:   a.AgentID,
		ExpiresAt: time.Now().Add(leaseDuration).UnixMilli(),
	}
	a.LeaseID = lease.LeaseID
	r.leases[lease.LeaseID] = lease
	copy := *lease
	return &copy, nil
}

func (r *agentRegistry) renew(leaseID string) error {
	now := time.Now().UnixMilli()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.expireLeasesLocked(now)

	lease := r.leases[leaseID]
	if lease == nil {
		return errLeaseLost
	}
	lease.ExpiresAt = time.Now().Add(leaseDuration).UnixMilli()
	return nil
}

func (r *agentRegistry) release(leaseID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	lease := r.leases[leaseID]
	if lease == nil {
		return errLeaseLost
	}
	delete(r.leases, leaseID)
	r.clearLeaseWhenIdleLocked(lease)
	return nil
}

func (r *agentRegistry) beginCall(leaseID string) (*agentSession, func(), error) {
	now := time.Now().UnixMilli()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.expireLeasesLocked(now)

	lease := r.leases[leaseID]
	if lease == nil {
		return nil, nil, errLeaseLost
	}
	a := r.agents[lease.AgentID]
	if a == nil || a.LeaseID != leaseID {
		delete(r.leases, leaseID)
		return nil, nil, errLeaseLost
	}
	a.activeCalls++
	session := a.session
	return session, func() {
		r.endCall(lease.AgentID, leaseID, session)
	}, nil
}

func (r *agentRegistry) endCall(agentID, leaseID string, session *agentSession) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.agents[agentID]
	if a == nil || a.session != session || a.activeCalls == 0 {
		return
	}
	a.activeCalls--
	if a.activeCalls == 0 && a.LeaseID == leaseID && r.leases[leaseID] == nil {
		a.LeaseID = ""
	}
}

func (r *agentRegistry) cleanup() []*agentSession {
	now := time.Now()
	cutoff := now.Add(-heartbeatExpiry).UnixMilli()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.expireLeasesLocked(now.UnixMilli())

	stale := make([]*agentSession, 0)
	for agentID, a := range r.agents {
		if a.LastSeenAt < cutoff {
			if a.LeaseID != "" {
				delete(r.leases, a.LeaseID)
			}
			delete(r.agents, agentID)
			stale = append(stale, a.session)
		}
	}
	return stale
}

func (r *agentRegistry) closeAll() []*agentSession {
	r.mu.Lock()
	defer r.mu.Unlock()
	sessions := make([]*agentSession, 0, len(r.agents))
	for _, a := range r.agents {
		sessions = append(sessions, a.session)
	}
	r.agents = make(map[string]*agent)
	r.leases = make(map[string]*agentLease)
	return sessions
}

func (r *agentRegistry) expireLeasesLocked(now int64) {
	for leaseID, lease := range r.leases {
		if lease.ExpiresAt <= now {
			delete(r.leases, leaseID)
			r.clearLeaseWhenIdleLocked(lease)
		}
	}
}

func (r *agentRegistry) clearLeaseWhenIdleLocked(lease *agentLease) {
	if a := r.agents[lease.AgentID]; a != nil &&
		a.LeaseID == lease.LeaseID &&
		a.activeCalls == 0 {
		a.LeaseID = ""
	}
}

func randomID() string {
	value := make([]byte, 16)
	if _, err := cryptorand.Read(value); err != nil {
		panic(err)
	}
	return hex.EncodeToString(value)
}
