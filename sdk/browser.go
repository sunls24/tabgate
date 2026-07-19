package tabgate

import (
	"context"
	"net/http"
	"net/url"

	"tabgate/internal/api"
)

type Browser struct {
	agent *Agent
}

type tabOptions struct {
	active bool
}

type TabOption func(*tabOptions)

func WithTabActive(active bool) TabOption {
	return func(options *tabOptions) {
		options.active = active
	}
}

func (b *Browser) ListTabs(ctx context.Context) ([]TabInfo, error) {
	if err := b.agent.ensureOpen(); err != nil {
		return nil, err
	}

	var response api.ListTabsResponse
	if err := b.agent.client.do(
		ctx,
		http.MethodGet,
		"/v1/agent-leases/"+url.PathEscape(b.agent.leaseID)+"/browser/tabs",
		nil,
		&response,
	); err != nil {
		return nil, err
	}

	tabs := make([]TabInfo, len(response.Tabs))
	for index, tab := range response.Tabs {
		tabs[index] = tabInfoFromAPI(tab)
	}
	return tabs, nil
}

func (b *Browser) NewTab(ctx context.Context, options ...TabOption) (*Tab, error) {
	if err := b.agent.ensureOpen(); err != nil {
		return nil, err
	}
	settings := tabOptions{}
	for _, option := range options {
		option(&settings)
	}

	var response api.CreateTabResponse
	if err := b.agent.client.do(
		ctx,
		http.MethodPost,
		"/v1/agent-leases/"+url.PathEscape(b.agent.leaseID)+"/browser/tabs",
		api.CreateTabRequest{Active: settings.active},
		&response,
	); err != nil {
		return nil, err
	}
	return &Tab{agent: b.agent, id: TabID(response.Tab.ID)}, nil
}

func (b *Browser) Tab(id TabID) *Tab {
	return &Tab{agent: b.agent, id: id}
}
