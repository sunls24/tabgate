package tabgate

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"tabgate/internal/api"
)

type TabID int

type TabInfo struct {
	ID           TabID
	WindowID     int
	Index        int
	URL          string
	Title        string
	Active       bool
	Pinned       bool
	Status       string
	Controllable bool
}

type Tab struct {
	agent *Agent
	id    TabID
}

func (t *Tab) ID() TabID {
	return t.id
}

func (t *Tab) Close(ctx context.Context) error {
	if err := t.agent.ensureOpen(); err != nil {
		return err
	}
	return t.agent.client.do(
		ctx,
		http.MethodDelete,
		t.tabPath(),
		nil,
		nil,
	)
}

func (t *Tab) tabPath() string {
	return "/v1/agent-leases/" + url.PathEscape(t.agent.leaseID) +
		"/browser/tabs/" + strconv.Itoa(int(t.id))
}

func tabInfoFromAPI(tab api.TabInfo) TabInfo {
	return TabInfo{
		ID:           TabID(tab.ID),
		WindowID:     tab.WindowID,
		Index:        tab.Index,
		URL:          tab.URL,
		Title:        tab.Title,
		Active:       tab.Active,
		Pinned:       tab.Pinned,
		Status:       tab.Status,
		Controllable: tab.Controllable,
	}
}
