package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	wireapi "tabgate/internal/api"
)

func TestAgentRegistrationAndHealth(t *testing.T) {
	testServer := httptest.NewServer(newGateway().handler())
	defer testServer.Close()
	conn := registerTestAgent(t, testServer.URL, "agent-1", []string{"profile.xhs", "login.xhs"})
	defer conn.CloseNow()

	healthResponse, err := http.Get(testServer.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	defer healthResponse.Body.Close()
	var health struct {
		Status string `json:"status"`
		Agents int    `json:"agents"`
	}
	if err := json.NewDecoder(healthResponse.Body).Decode(&health); err != nil {
		t.Fatal(err)
	}
	if health.Status != "ok" || health.Agents != 1 {
		t.Fatalf("unexpected health response: %+v", health)
	}
}

func TestAcquireAndBrowserAutomation(t *testing.T) {
	testServer := httptest.NewServer(newGateway().handler())
	defer testServer.Close()
	conn := registerTestAgent(t, testServer.URL, "agent-1", []string{"profile.xhs"})
	defer conn.CloseNow()

	acquireResponse := postJSON(t, testServer.URL+"/v1/agent-leases", wireapi.AcquireAgentRequest{
		Tags: []string{"profile.xhs"},
	})
	defer acquireResponse.Body.Close()
	if acquireResponse.StatusCode != http.StatusCreated {
		t.Fatalf("unexpected acquire status: %s", acquireResponse.Status)
	}
	var lease wireapi.AcquireAgentResponse
	if err := json.NewDecoder(acquireResponse.Body).Decode(&lease); err != nil {
		t.Fatal(err)
	}
	if lease.LeaseID == "" || lease.RenewIntervalMS != leaseRenewInterval.Milliseconds() {
		t.Fatalf("unexpected lease: %+v", lease)
	}
	secondAcquire := postJSON(t, testServer.URL+"/v1/agent-leases", wireapi.AcquireAgentRequest{})
	secondAcquire.Body.Close()
	if secondAcquire.StatusCode != http.StatusConflict {
		t.Fatalf("leased agent was selected twice: %s", secondAcquire.Status)
	}

	tabsRequest, _ := http.NewRequest(
		http.MethodGet,
		testServer.URL+"/v1/agent-leases/"+lease.LeaseID+"/browser/tabs",
		nil,
	)
	tabsResponse, rpcRequest := proxyAgentRequest(t, conn, tabsRequest, "browser.tabs.list", wireapi.ListTabsResponse{
		Tabs: []wireapi.TabInfo{{ID: 42, URL: "https://example.com", Controllable: true}},
	})
	defer tabsResponse.Body.Close()
	if len(rpcRequest.Params) != 0 && string(rpcRequest.Params) != "null" {
		t.Fatalf("unexpected list params: %s", rpcRequest.Params)
	}
	var tabs wireapi.ListTabsResponse
	if err := json.NewDecoder(tabsResponse.Body).Decode(&tabs); err != nil {
		t.Fatal(err)
	}
	if tabsResponse.StatusCode != http.StatusOK || len(tabs.Tabs) != 1 || tabs.Tabs[0].ID != 42 {
		t.Fatalf("unexpected tabs response: %+v", tabs)
	}

	createRequest := newJSONRequest(
		t,
		http.MethodPost,
		testServer.URL+"/v1/agent-leases/"+lease.LeaseID+"/browser/tabs",
		wireapi.CreateTabRequest{Active: false},
	)
	createResponse, rpcRequest := proxyAgentRequest(t, conn, createRequest, "browser.tabs.create", wireapi.CreateTabResponse{
		Tab: wireapi.TabInfo{ID: 42, URL: "about:blank", Controllable: true},
	})
	defer createResponse.Body.Close()
	var createParams wireapi.CreateTabRequest
	if err := json.Unmarshal(rpcRequest.Params, &createParams); err != nil {
		t.Fatal(err)
	}
	if createResponse.StatusCode != http.StatusCreated || createParams.Active {
		t.Fatalf("unexpected create request: status=%s params=%+v", createResponse.Status, createParams)
	}

	actions := wireapi.ExecuteActionsRequest{
		TimeoutMS: 5_000,
		Steps: []wireapi.ActionStep{
			{ID: "fill", Action: "fill", Selector: "#keyword", Value: "TabGate"},
			{ID: "read", Action: "text", Selector: "#result"},
			{
				ID:       "extract",
				Action:   "extract",
				Selector: ".result",
				Fields: []wireapi.ExtractField{
					{Name: "title", Selector: "h3"},
					{Name: "url", Selector: "a", Attribute: "href"},
				},
			},
		},
	}
	actionRequest := newJSONRequest(
		t,
		http.MethodPost,
		testServer.URL+"/v1/agent-leases/"+lease.LeaseID+"/browser/tabs/42/actions",
		actions,
	)
	text := "done"
	actionResponse, rpcRequest := proxyAgentRequest(t, conn, actionRequest, "page.execute", wireapi.ExecuteActionsResponse{
		Results: []wireapi.ActionResult{
			{ID: "read", Text: &text},
			{
				ID: "extract",
				Extract: &wireapi.ExtractResult{
					Items: []map[string]string{{"title": "TabGate"}},
				},
			},
		},
	})
	defer actionResponse.Body.Close()
	var actionParams wireapi.ExecuteActionsParams
	if err := json.Unmarshal(rpcRequest.Params, &actionParams); err != nil {
		t.Fatal(err)
	}
	if actionParams.TabID != 42 ||
		len(actionParams.Steps) != 3 ||
		actionParams.Steps[0].Value != "TabGate" ||
		actionParams.Steps[2].Fields[1].Attribute != "href" {
		t.Fatalf("unexpected action params: %+v", actionParams)
	}
	var execution wireapi.ExecuteActionsResponse
	if err := json.NewDecoder(actionResponse.Body).Decode(&execution); err != nil {
		t.Fatal(err)
	}
	if len(execution.Results) != 2 ||
		execution.Results[0].Text == nil ||
		*execution.Results[0].Text != "done" ||
		execution.Results[1].Extract.Items[0]["title"] != "TabGate" {
		t.Fatalf("unexpected action response: %+v", execution)
	}

	closeRequest, _ := http.NewRequest(
		http.MethodDelete,
		testServer.URL+"/v1/agent-leases/"+lease.LeaseID+"/browser/tabs/42",
		nil,
	)
	closeResponse, rpcRequest := proxyAgentRequest(t, conn, closeRequest, "browser.tabs.close", struct{}{})
	closeResponse.Body.Close()
	var closeParams struct {
		TabID int `json:"tabId"`
	}
	if err := json.Unmarshal(rpcRequest.Params, &closeParams); err != nil {
		t.Fatal(err)
	}
	if closeResponse.StatusCode != http.StatusNoContent || closeParams.TabID != 42 {
		t.Fatalf("unexpected close request: status=%s params=%+v", closeResponse.Status, closeParams)
	}

	releaseRequest, err := http.NewRequest(
		http.MethodDelete,
		testServer.URL+"/v1/agent-leases/"+lease.LeaseID,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	releaseResponse, err := http.DefaultClient.Do(releaseRequest)
	if err != nil {
		t.Fatal(err)
	}
	releaseResponse.Body.Close()
	if releaseResponse.StatusCode != http.StatusNoContent {
		t.Fatalf("unexpected release status: %s", releaseResponse.Status)
	}
}

func TestCanceledActionSendsRPCNotification(t *testing.T) {
	testServer := httptest.NewServer(newGateway().handler())
	defer testServer.Close()
	conn := registerTestAgent(t, testServer.URL, "agent-1", nil)
	defer conn.CloseNow()

	leaseResponse := postJSON(t, testServer.URL+"/v1/agent-leases", wireapi.AcquireAgentRequest{})
	defer leaseResponse.Body.Close()
	var lease wireapi.AcquireAgentResponse
	if err := json.NewDecoder(leaseResponse.Body).Decode(&lease); err != nil {
		t.Fatal(err)
	}

	request := newJSONRequest(
		t,
		http.MethodPost,
		testServer.URL+"/v1/agent-leases/"+lease.LeaseID+"/browser/tabs/1/actions",
		wireapi.ExecuteActionsRequest{
			TimeoutMS: 60_000,
			Steps:     []wireapi.ActionStep{{Action: "text", Selector: "#result"}},
		},
	)
	requestContext, cancelRequest := context.WithCancel(context.Background())
	request = request.WithContext(requestContext)
	requestDone := make(chan error, 1)
	go func() {
		response, err := http.DefaultClient.Do(request)
		if response != nil {
			response.Body.Close()
		}
		requestDone <- err
	}()

	var actionRequest rpcMessage
	if err := wsjson.Read(context.Background(), conn, &actionRequest); err != nil {
		t.Fatal(err)
	}
	cancelRequest()

	readContext, cancelRead := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelRead()
	var cancelNotification rpcMessage
	if err := wsjson.Read(readContext, conn, &cancelNotification); err != nil {
		t.Fatal(err)
	}
	if cancelNotification.Method != "rpc.cancel" || len(cancelNotification.ID) != 0 {
		t.Fatalf("unexpected cancel notification: %+v", cancelNotification)
	}
	var cancelParams struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(cancelNotification.Params, &cancelParams); err != nil {
		t.Fatal(err)
	}
	var actionID string
	if err := json.Unmarshal(actionRequest.ID, &actionID); err != nil {
		t.Fatal(err)
	}
	if cancelParams.ID != actionID {
		t.Fatalf("unexpected canceled request: got %q want %q", cancelParams.ID, actionID)
	}
	<-requestDone
}

func TestExecuteActionsRejectsEmptySteps(t *testing.T) {
	testServer := httptest.NewServer(newGateway().handler())
	defer testServer.Close()
	conn := registerTestAgent(t, testServer.URL, "agent-1", nil)
	defer conn.CloseNow()

	leaseResponse := postJSON(t, testServer.URL+"/v1/agent-leases", wireapi.AcquireAgentRequest{})
	defer leaseResponse.Body.Close()
	var lease wireapi.AcquireAgentResponse
	if err := json.NewDecoder(leaseResponse.Body).Decode(&lease); err != nil {
		t.Fatal(err)
	}
	response := postJSON(
		t,
		testServer.URL+"/v1/agent-leases/"+lease.LeaseID+"/browser/tabs/1/actions",
		wireapi.ExecuteActionsRequest{},
	)
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("unexpected status: %s", response.Status)
	}
}

func TestAcquireReturnsNoAgentForMissingTags(t *testing.T) {
	testServer := httptest.NewServer(newGateway().handler())
	defer testServer.Close()
	conn := registerTestAgent(t, testServer.URL, "agent-1", []string{"profile.xhs"})
	defer conn.CloseNow()

	response := postJSON(t, testServer.URL+"/v1/agent-leases", wireapi.AcquireAgentRequest{
		Tags: []string{"profile.douyin"},
	})
	defer response.Body.Close()
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("unexpected status: %s", response.Status)
	}
	var value wireapi.ErrorResponse
	if err := json.NewDecoder(response.Body).Decode(&value); err != nil {
		t.Fatal(err)
	}
	if value.Error.Code != "no_agent_available" {
		t.Fatalf("unexpected error: %+v", value.Error)
	}
}

func TestAcquireRejectsOversizedBody(t *testing.T) {
	testServer := httptest.NewServer(newGateway().handler())
	defer testServer.Close()

	body := strings.NewReader(`{}` + strings.Repeat(" ", maxRequestBodyBytes))
	response, err := http.Post(testServer.URL+"/v1/agent-leases", "application/json", body)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("unexpected status: %s", response.Status)
	}
}

func TestAgentCanUpdateTags(t *testing.T) {
	g := newGateway()
	testServer := httptest.NewServer(g.handler())
	defer testServer.Close()
	first := registerTestAgent(t, testServer.URL, "agent-1", []string{"profile.xhs"})
	defer first.CloseNow()

	if err := wsjson.Write(context.Background(), first, rpcRequest{
		JSONRPC: "2.0",
		ID:      "ext:2",
		Method:  "agent.tags.update",
		Params:  updateTagsParams{Tags: []string{"login.xhs"}},
	}); err != nil {
		t.Fatal(err)
	}
	var response rpcMessage
	if err := wsjson.Read(context.Background(), first, &response); err != nil {
		t.Fatal(err)
	}
	if string(response.ID) != `"ext:2"` || response.Error != nil {
		t.Fatalf("unexpected update response: %+v", response)
	}
	acquire := postJSON(t, testServer.URL+"/v1/agent-leases", wireapi.AcquireAgentRequest{
		Tags: []string{"login.xhs"},
	})
	defer acquire.Body.Close()
	if acquire.StatusCode != http.StatusCreated {
		t.Fatalf("updated tag was not selectable: %s", acquire.Status)
	}
}

func TestRegistryRemoveIgnoresReplacedSession(t *testing.T) {
	registry := newAgentRegistry()
	previousSession := &agentSession{}
	currentSession := &agentSession{}
	registry.register(&agent{AgentID: "agent-1", session: previousSession})
	registry.register(&agent{AgentID: "agent-1", session: currentSession})

	registry.remove("agent-1", previousSession)
	if registry.count() != 1 {
		t.Fatal("replaced session must not remove the current agent")
	}
	registry.remove("agent-1", currentSession)
	if registry.count() != 0 {
		t.Fatal("current session must remove the agent")
	}
}

func TestRegistryUpdateTagsKeepsLease(t *testing.T) {
	registry := newAgentRegistry()
	session := &agentSession{}
	registered := &agent{
		AgentID: "agent-1",
		Tags:    []string{"profile.xhs"},
		session: session,
	}
	registry.register(registered)
	lease, err := registry.acquire(nil)
	if err != nil {
		t.Fatal(err)
	}

	registry.updateTags("agent-1", session, []string{"login.xhs"})
	leasedSession, endCall, err := registry.beginCall(lease.LeaseID)
	if err != nil {
		t.Fatalf("tag update invalidated lease: %v", err)
	}
	endCall()
	if leasedSession != session {
		t.Fatal("tag update changed the leased session")
	}
	if len(registered.Tags) != 1 || registered.Tags[0] != "login.xhs" {
		t.Fatalf("unexpected updated tags: %v", registered.Tags)
	}
}

func TestRegistryDoesNotReassignAgentDuringReleasedCall(t *testing.T) {
	registry := newAgentRegistry()
	session := &agentSession{}
	registry.register(&agent{AgentID: "agent-1", session: session})
	lease, err := registry.acquire(nil)
	if err != nil {
		t.Fatal(err)
	}

	leasedSession, endCall, err := registry.beginCall(lease.LeaseID)
	if err != nil {
		t.Fatal(err)
	}
	if leasedSession != session {
		t.Fatal("unexpected leased session")
	}
	if err := registry.release(lease.LeaseID); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.acquire(nil); !errors.Is(err, errNoAgentAvailable) {
		t.Fatalf("agent was reassigned during an active call: %v", err)
	}

	endCall()
	if _, err := registry.acquire(nil); err != nil {
		t.Fatalf("agent was not released after the call ended: %v", err)
	}
}

func registerTestAgent(t *testing.T, serverURL, agentID string, agentTags []string) *websocket.Conn {
	t.Helper()
	ctx := context.Background()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(serverURL, "http")+"/agent", nil)
	if err != nil {
		t.Fatal(err)
	}

	if err := wsjson.Write(ctx, conn, rpcRequest{
		JSONRPC: "2.0",
		ID:      "ext:1",
		Method:  "agent.register",
		Params: registerParams{
			AgentID: agentID,
			Tags:    agentTags,
		},
	}); err != nil {
		conn.CloseNow()
		t.Fatal(err)
	}

	var response rpcMessage
	if err := wsjson.Read(ctx, conn, &response); err != nil {
		conn.CloseNow()
		t.Fatal(err)
	}
	if response.Error != nil || len(response.Result) == 0 {
		conn.CloseNow()
		t.Fatalf("unexpected registration response: %+v", response)
	}
	var result registerResult
	if err := json.Unmarshal(response.Result, &result); err != nil {
		conn.CloseNow()
		t.Fatal(err)
	}
	if result.HeartbeatIntervalMS != heartbeatInterval.Milliseconds() {
		conn.CloseNow()
		t.Fatalf("unexpected registration result: %+v", result)
	}
	return conn
}

func postJSON(t *testing.T, endpoint string, value any) *http.Response {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.Post(endpoint, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func newJSONRequest(t *testing.T, method, endpoint string, value any) *http.Request {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(method, endpoint, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	return request
}

func proxyAgentRequest(
	t *testing.T,
	conn *websocket.Conn,
	request *http.Request,
	expectedMethod string,
	result any,
) (*http.Response, rpcMessage) {
	t.Helper()
	type httpResult struct {
		response *http.Response
		err      error
	}
	responseCh := make(chan httpResult, 1)
	go func() {
		response, err := http.DefaultClient.Do(request)
		responseCh <- httpResult{response: response, err: err}
	}()

	var rpcRequest rpcMessage
	if err := wsjson.Read(context.Background(), conn, &rpcRequest); err != nil {
		t.Fatal(err)
	}
	if rpcRequest.Method != expectedMethod || len(rpcRequest.ID) == 0 {
		t.Fatalf("unexpected agent request: %+v", rpcRequest)
	}
	if err := wsjson.Write(context.Background(), conn, rpcResponse{
		JSONRPC: "2.0",
		ID:      rpcRequest.ID,
		Result:  result,
	}); err != nil {
		t.Fatal(err)
	}

	outcome := <-responseCh
	if outcome.err != nil {
		t.Fatal(outcome.err)
	}
	return outcome.response, rpcRequest
}
