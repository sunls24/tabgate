package tabgate_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	wireapi "tabgate/internal/api"
	tabgate "tabgate/sdk"
)

func TestClientAgentLifecycle(t *testing.T) {
	var acquiredTags []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.Method == http.MethodPost && req.URL.Path == "/v1/agent-leases":
			var request wireapi.AcquireAgentRequest
			if err := json.NewDecoder(req.Body).Decode(&request); err != nil {
				t.Error(err)
			}
			acquiredTags = request.Tags
			writeTestJSON(w, http.StatusCreated, wireapi.AcquireAgentResponse{
				LeaseID:         "lease-1",
				RenewIntervalMS: int64(time.Hour / time.Millisecond),
			})
		case req.Method == http.MethodGet && req.URL.Path == "/v1/agent-leases/lease-1/browser/tabs":
			writeTestJSON(w, http.StatusOK, wireapi.ListTabsResponse{
				Tabs: []wireapi.TabInfo{{ID: 7, URL: "https://existing.example", Controllable: true}},
			})
		case req.Method == http.MethodPost && req.URL.Path == "/v1/agent-leases/lease-1/browser/tabs":
			var request wireapi.CreateTabRequest
			if err := json.NewDecoder(req.Body).Decode(&request); err != nil {
				t.Error(err)
			}
			writeTestJSON(w, http.StatusCreated, wireapi.CreateTabResponse{
				Tab: wireapi.TabInfo{ID: 42, Active: request.Active, Controllable: true},
			})
		case req.Method == http.MethodPost && req.URL.Path == "/v1/agent-leases/lease-1/browser/tabs/42/actions":
			var request wireapi.ExecuteActionsRequest
			if err := json.NewDecoder(req.Body).Decode(&request); err != nil {
				t.Error(err)
			}
			results := make([]wireapi.ActionResult, 0, len(request.Steps))
			for _, step := range request.Steps {
				switch step.Action {
				case "navigate":
					results = append(results, wireapi.ActionResult{
						ID:  step.ID,
						Tab: &wireapi.TabInfo{ID: 42, URL: step.URL, Controllable: true},
					})
				case "text":
					text := "done"
					results = append(results, wireapi.ActionResult{
						ID:   step.ID,
						Text: &text,
					})
				case "extract":
					results = append(results, wireapi.ActionResult{
						ID: step.ID,
						Extract: &wireapi.ExtractResult{
							Items: []map[string]string{{
								"title": "TabGate",
								"url":   "https://example.com/tabgate",
							}},
						},
					})
				}
			}
			writeTestJSON(w, http.StatusOK, wireapi.ExecuteActionsResponse{Results: results})
		case req.Method == http.MethodDelete && req.URL.Path == "/v1/agent-leases/lease-1/browser/tabs/42":
			w.WriteHeader(http.StatusNoContent)
		case req.Method == http.MethodDelete && req.URL.Path == "/v1/agent-leases/lease-1":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()

	client, err := tabgate.NewClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := client.Acquire(context.Background(), "Profile.XHS")
	if err != nil {
		t.Fatal(err)
	}
	if len(acquiredTags) != 1 || acquiredTags[0] != "profile.xhs" {
		t.Fatalf("unexpected tags: %v", acquiredTags)
	}
	tabs, err := agent.Browser().ListTabs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(tabs) != 1 || tabs[0].ID != 7 {
		t.Fatalf("unexpected tabs: %+v", tabs)
	}
	tab, err := agent.Browser().NewTab(context.Background(), tabgate.WithTabActive(true))
	if err != nil {
		t.Fatal(err)
	}
	result, err := tab.Run(
		context.Background(),
		tabgate.Navigate("https://example.com").WithID("navigate"),
		tabgate.Fill("#keyword", "TabGate"),
		tabgate.Click("#submit"),
		tabgate.ReadText("#result").WithID("read"),
		tabgate.ExtractAll(
			".result",
			tabgate.TextField("title", "h3"),
			tabgate.AttrField("url", "a", "href"),
		).WithID("extract"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 3 ||
		result[0].Tab.URL != "https://example.com" ||
		*result[1].Text != "done" ||
		result[2].Extract[0]["title"] != "TabGate" {
		t.Fatalf("unexpected execution result: %+v", result)
	}
	if err := tab.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := agent.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestClientMapsNoAgentError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeTestJSON(w, http.StatusConflict, wireapi.ErrorResponse{Error: wireapi.Error{
			Code:    "no_agent_available",
			Message: "no matching agent is currently available",
		}})
	}))
	defer server.Close()

	client, err := tabgate.NewClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Acquire(context.Background())
	if !errors.Is(err, tabgate.ErrNoAgentAvailable) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAgentCloseIsIdempotentAfterReleaseFailure(t *testing.T) {
	var releaseAttempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.Method == http.MethodPost && req.URL.Path == "/v1/agent-leases":
			writeTestJSON(w, http.StatusCreated, wireapi.AcquireAgentResponse{
				LeaseID:         "lease-1",
				RenewIntervalMS: int64(time.Hour / time.Millisecond),
			})
		case req.Method == http.MethodDelete && req.URL.Path == "/v1/agent-leases/lease-1":
			releaseAttempts.Add(1)
			writeTestJSON(w, http.StatusServiceUnavailable, wireapi.ErrorResponse{Error: wireapi.Error{
				Code:    "temporarily_unavailable",
				Message: "try again",
			}})
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()

	client, err := tabgate.NewClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := client.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	firstErr := agent.Close(context.Background())
	if firstErr == nil {
		t.Fatal("expected the first release to fail")
	}
	if _, err := agent.Browser().ListTabs(context.Background()); !errors.Is(err, tabgate.ErrLeaseLost) {
		t.Fatalf("agent remained usable after close started: %v", err)
	}
	if err := agent.Close(context.Background()); err != firstErr {
		t.Fatalf("subsequent close returned a different result: %v", err)
	}
	if releaseAttempts.Load() != 1 {
		t.Fatalf("unexpected release attempts: %d", releaseAttempts.Load())
	}
}

func TestExecutionErrorUnwrapsActionFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/v1/agent-leases":
			writeTestJSON(w, http.StatusCreated, wireapi.AcquireAgentResponse{
				LeaseID:         "lease-1",
				RenewIntervalMS: int64(time.Hour / time.Millisecond),
			})
		case "/v1/agent-leases/lease-1/browser/tabs/42/actions":
			writeTestJSON(w, http.StatusOK, wireapi.ExecuteActionsResponse{
				Failure: &wireapi.ActionFailure{
					StepIndex: 0,
					StepID:    "submit",
					Action:    "click",
					Error: wireapi.Error{
						Code:    "selector_timeout",
						Message: "selector timed out",
					},
				},
			})
		case "/v1/agent-leases/lease-1":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()

	client, err := tabgate.NewClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := client.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Close(context.Background())
	tooMany := make([]tabgate.Action, 33)
	for index := range tooMany {
		tooMany[index] = tabgate.Click("button")
	}
	if _, err := agent.Browser().Tab(42).Run(context.Background(), tooMany...); !errors.Is(err, tabgate.ErrInvalidArgument) {
		t.Fatalf("unexpected oversized batch error: %v", err)
	}
	_, err = agent.Browser().Tab(42).Run(
		context.Background(),
		tabgate.Click("#submit").WithID("submit"),
	)
	if !errors.Is(err, tabgate.ErrSelectorTimeout) {
		t.Fatalf("unexpected execution error: %v", err)
	}
	var executionError *tabgate.ExecutionError
	if !errors.As(err, &executionError) || executionError.Failure.StepID != "submit" {
		t.Fatalf("missing execution failure: %#v", err)
	}
}

func TestSingleActionsRejectMissingResults(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.Method == http.MethodPost && req.URL.Path == "/v1/agent-leases":
			writeTestJSON(w, http.StatusCreated, wireapi.AcquireAgentResponse{
				LeaseID:         "lease-1",
				RenewIntervalMS: int64(time.Hour / time.Millisecond),
			})
		case req.Method == http.MethodPost &&
			req.URL.Path == "/v1/agent-leases/lease-1/browser/tabs/42/actions":
			writeTestJSON(w, http.StatusOK, wireapi.ExecuteActionsResponse{})
		case req.Method == http.MethodDelete && req.URL.Path == "/v1/agent-leases/lease-1":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()

	client, err := tabgate.NewClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := client.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Close(context.Background())
	tab := agent.Browser().Tab(42)

	if _, err := tab.Navigate(context.Background(), "https://example.com"); err == nil {
		t.Fatal("navigate accepted a missing result")
	}
	if _, err := tab.Text(context.Background(), "body"); err == nil {
		t.Fatal("text accepted a missing result")
	}
	if _, err := tab.ExtractAll(
		context.Background(),
		".item",
		tabgate.TextField("title", "h2"),
	); err == nil {
		t.Fatal("extract accepted a missing result")
	}
}

func writeTestJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
