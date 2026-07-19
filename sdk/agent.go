package tabgate

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"tabgate/internal/api"
	"tabgate/internal/tags"
)

type Agent struct {
	client    *Client
	leaseID   string
	stopRenew context.CancelFunc
	renewDone chan struct{}
	closeOnce sync.Once
	closed    atomic.Bool
	closeErr  error
}

func (c *Client) Acquire(ctx context.Context, tagValues ...string) (*Agent, error) {
	normalizedTags, err := tags.Normalize(tagValues)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidArgument, err)
	}

	var response api.AcquireAgentResponse
	if err := c.do(ctx, http.MethodPost, "/v1/agent-leases", api.AcquireAgentRequest{
		Tags: normalizedTags,
	}, &response); err != nil {
		return nil, err
	}

	renewInterval := time.Duration(response.RenewIntervalMS) * time.Millisecond
	renewContext, stopRenew := context.WithCancel(context.Background())
	agent := &Agent{
		client:    c,
		leaseID:   response.LeaseID,
		stopRenew: stopRenew,
		renewDone: make(chan struct{}),
	}
	go agent.renewLoop(renewContext, renewInterval)
	return agent, nil
}

func (a *Agent) Browser() *Browser {
	return &Browser{agent: a}
}

func (a *Agent) Close(ctx context.Context) error {
	a.closeOnce.Do(func() {
		a.closed.Store(true)
		a.stopRenew()
		<-a.renewDone
		err := a.client.do(
			ctx,
			http.MethodDelete,
			"/v1/agent-leases/"+url.PathEscape(a.leaseID),
			nil,
			nil,
		)
		if !errors.Is(err, ErrLeaseLost) {
			a.closeErr = err
		}
	})
	return a.closeErr
}

func (a *Agent) ensureOpen() error {
	if a.closed.Load() {
		return ErrLeaseLost
	}
	return nil
}

func (a *Agent) renewLoop(ctx context.Context, interval time.Duration) {
	defer close(a.renewDone)
	if interval <= 0 {
		return
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			renewCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := a.client.do(
				renewCtx,
				http.MethodPost,
				"/v1/agent-leases/"+url.PathEscape(a.leaseID)+"/renew",
				nil,
				nil,
			)
			cancel()
			if errors.Is(err, ErrLeaseLost) {
				return
			}
		}
	}
}
