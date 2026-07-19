package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	wireapi "tabgate/internal/api"
	"tabgate/internal/tags"
)

var (
	errNoAgentAvailable = errors.New("no agent available")
	errLeaseLost        = errors.New("agent lease lost")
)

const (
	commandTimeout          = 10 * time.Second
	executionDefaultTimeout = 60 * time.Second
	executionMaxTimeout     = 5 * time.Minute
	commandTimeoutGrace     = 2 * time.Second
	maxExecutionSteps       = 32
	maxRequestBodyBytes     = 1 << 20
)

type registerParams struct {
	AgentID string   `json:"agentId"`
	Tags    []string `json:"tags,omitempty"`
}

type registerResult struct {
	HeartbeatIntervalMS int64 `json:"heartbeatIntervalMs"`
}

type updateTagsParams struct {
	Tags []string `json:"tags"`
}

type gateway struct {
	registry *agentRegistry
}

func newGateway() *gateway {
	return &gateway{registry: newAgentRegistry()}
}

func (g *gateway) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", g.health)
	mux.HandleFunc("POST /v1/agent-leases", g.acquireAgent)
	mux.HandleFunc("POST /v1/agent-leases/{leaseID}/renew", g.renewLease)
	mux.HandleFunc("DELETE /v1/agent-leases/{leaseID}", g.releaseLease)
	mux.HandleFunc("GET /v1/agent-leases/{leaseID}/browser/tabs", g.listTabs)
	mux.HandleFunc("POST /v1/agent-leases/{leaseID}/browser/tabs", g.createTab)
	mux.HandleFunc("DELETE /v1/agent-leases/{leaseID}/browser/tabs/{tabID}", g.closeTab)
	mux.HandleFunc("POST /v1/agent-leases/{leaseID}/browser/tabs/{tabID}/actions", g.executeActions)
	mux.HandleFunc("GET /agent", g.connectAgent)
	return mux
}

func (g *gateway) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"agents": g.registry.count(),
	})
}

func (g *gateway) acquireAgent(w http.ResponseWriter, req *http.Request) {
	var request wireapi.AcquireAgentRequest
	if err := decodeJSON(w, req, &request); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	normalized, err := tags.Normalize(request.Tags)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	lease, err := g.registry.acquire(normalized)
	if err != nil {
		writeAPIError(w, http.StatusConflict, "no_agent_available", "no matching agent is currently available")
		return
	}
	writeJSON(w, http.StatusCreated, wireapi.AcquireAgentResponse{
		LeaseID:         lease.LeaseID,
		RenewIntervalMS: leaseRenewInterval.Milliseconds(),
	})
}

func (g *gateway) renewLease(w http.ResponseWriter, req *http.Request) {
	if err := g.registry.renew(req.PathValue("leaseID")); err != nil {
		writeAPIError(w, http.StatusNotFound, "lease_lost", "agent lease no longer exists")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (g *gateway) releaseLease(w http.ResponseWriter, req *http.Request) {
	if err := g.registry.release(req.PathValue("leaseID")); err != nil {
		writeAPIError(w, http.StatusNotFound, "lease_lost", "agent lease no longer exists")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (g *gateway) listTabs(w http.ResponseWriter, req *http.Request) {
	var result wireapi.ListTabsResponse
	if g.callAgent(w, req, commandTimeout, "browser.tabs.list", nil, &result) {
		writeJSON(w, http.StatusOK, result)
	}
}

func (g *gateway) createTab(w http.ResponseWriter, req *http.Request) {
	var request wireapi.CreateTabRequest
	if err := decodeJSON(w, req, &request); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	var result wireapi.CreateTabResponse
	if g.callAgent(w, req, commandTimeout, "browser.tabs.create", request, &result) {
		writeJSON(w, http.StatusCreated, result)
	}
}

func (g *gateway) closeTab(w http.ResponseWriter, req *http.Request) {
	tabID, err := parseTabID(req.PathValue("tabID"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	if g.callAgent(w, req, commandTimeout, "browser.tabs.close", map[string]int{"tabId": tabID}, nil) {
		w.WriteHeader(http.StatusNoContent)
	}
}

func (g *gateway) executeActions(w http.ResponseWriter, req *http.Request) {
	tabID, err := parseTabID(req.PathValue("tabID"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	var request wireapi.ExecuteActionsRequest
	if err := decodeJSON(w, req, &request); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	if len(request.Steps) == 0 || len(request.Steps) > maxExecutionSteps {
		writeAPIError(
			w,
			http.StatusBadRequest,
			"invalid_argument",
			fmt.Sprintf("steps must contain between 1 and %d actions", maxExecutionSteps),
		)
		return
	}
	timeout, err := executionTimeout(request.TimeoutMS)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}

	params := wireapi.ExecuteActionsParams{TabID: tabID, ExecuteActionsRequest: request}
	var result wireapi.ExecuteActionsResponse
	if g.callAgent(w, req, timeout+commandTimeoutGrace, "page.execute", params, &result) {
		writeJSON(w, http.StatusOK, result)
	}
}

func (g *gateway) callAgent(
	w http.ResponseWriter,
	req *http.Request,
	timeout time.Duration,
	method string,
	params any,
	result any,
) bool {
	session, endCall, err := g.registry.beginCall(req.PathValue("leaseID"))
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "lease_lost", "agent lease no longer exists")
		return false
	}
	defer endCall()

	ctx, cancel := context.WithTimeout(req.Context(), timeout)
	defer cancel()
	if err := session.call(ctx, method, params, result); err != nil {
		writeAgentCallError(w, err)
		return false
	}
	return true
}

func writeAgentCallError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		writeAPIError(w, http.StatusGatewayTimeout, "command_timeout", "agent command timed out")
	case errors.Is(err, errSessionClosed):
		writeAPIError(w, http.StatusServiceUnavailable, "agent_disconnected", "agent disconnected")
	default:
		var remoteError *remoteRPCError
		if errors.As(err, &remoteError) {
			var data struct {
				Code string `json:"code"`
			}
			_ = json.Unmarshal(remoteError.Data, &data)
			if data.Code != "" {
				writeAPIError(w, agentErrorStatus(data.Code), data.Code, remoteError.Message)
				return
			}
		}
		writeAPIError(w, http.StatusBadGateway, "agent_command_failed", err.Error())
	}
}

func agentErrorStatus(code string) int {
	switch code {
	case "invalid_argument", "invalid_selector":
		return http.StatusBadRequest
	case "tab_not_found":
		return http.StatusNotFound
	case "debugger_unavailable", "unsupported_page":
		return http.StatusServiceUnavailable
	default:
		return http.StatusBadGateway
	}
}

func parseTabID(value string) (int, error) {
	tabID, err := strconv.Atoi(value)
	if err != nil || tabID < 0 {
		return 0, errors.New("invalid tab ID")
	}
	return tabID, nil
}

func executionTimeout(value int64) (time.Duration, error) {
	if value == 0 {
		return executionDefaultTimeout, nil
	}
	timeout := time.Duration(value) * time.Millisecond
	if timeout <= 0 || timeout > executionMaxTimeout {
		return 0, fmt.Errorf(
			"timeoutMs must be between 1 and %d",
			executionMaxTimeout.Milliseconds(),
		)
	}
	return timeout, nil
}

func (g *gateway) connectAgent(w http.ResponseWriter, req *http.Request) {
	conn, err := websocket.Accept(w, req, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		slog.Warn("websocket upgrade failed", "error", err)
		return
	}
	conn.SetReadLimit(1 << 20)

	a, err := g.register(req.Context(), conn)
	if err != nil {
		_ = conn.Close(websocket.StatusPolicyViolation, err.Error())
		return
	}
	defer func() {
		g.registry.remove(a.AgentID, a.session)
		a.session.closeNow()
		slog.Info("agent disconnected", "agent_id", a.AgentID)
	}()

	for {
		var message rpcMessage
		if err := wsjson.Read(req.Context(), conn, &message); err != nil {
			return
		}
		if message.JSONRPC != "2.0" {
			a.session.replyError(req.Context(), message.ID, -32600, "Invalid Request")
			continue
		}
		if message.Method == "" {
			if len(message.ID) > 0 {
				a.session.deliver(message)
			}
			continue
		}

		switch message.Method {
		case "agent.heartbeat":
			g.registry.touch(a.AgentID, a.session)
		case "agent.tags.update":
			var params updateTagsParams
			if err := json.Unmarshal(message.Params, &params); err != nil {
				if len(message.ID) > 0 {
					a.session.replyError(req.Context(), message.ID, -32602, "Invalid params")
				}
				continue
			}
			normalizedTags, err := tags.Normalize(params.Tags)
			if err != nil {
				if len(message.ID) > 0 {
					a.session.replyError(req.Context(), message.ID, -32602, "Invalid params")
				}
				continue
			}
			g.registry.updateTags(a.AgentID, a.session, normalizedTags)
			if len(message.ID) > 0 {
				a.session.replyResult(req.Context(), message.ID, struct{}{})
			}
		default:
			if len(message.ID) > 0 {
				a.session.replyError(req.Context(), message.ID, -32601, "Method not found")
			}
		}
	}
}

func (g *gateway) register(ctx context.Context, conn *websocket.Conn) (*agent, error) {
	registerCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var request rpcMessage
	if err := wsjson.Read(registerCtx, conn, &request); err != nil {
		return nil, fmt.Errorf("registration required: %w", err)
	}
	if request.JSONRPC != "2.0" || request.Method != "agent.register" || len(request.ID) == 0 {
		return nil, errors.New("first message must be agent.register")
	}

	var params registerParams
	if err := json.Unmarshal(request.Params, &params); err != nil {
		return nil, errors.New("invalid registration params")
	}
	if params.AgentID == "" {
		return nil, errors.New("agentId is required")
	}
	normalizedTags, err := tags.Normalize(params.Tags)
	if err != nil {
		return nil, fmt.Errorf("invalid registration tags: %w", err)
	}

	now := time.Now().UnixMilli()
	session := newAgentSession(conn)
	a := &agent{
		AgentID:    params.AgentID,
		Tags:       normalizedTags,
		LastSeenAt: now,
		session:    session,
	}
	if previous := g.registry.register(a); previous != nil {
		go previous.session.close(websocket.StatusPolicyViolation, "replaced by newer connection")
	}

	if err := session.write(registerCtx, rpcResponse{
		JSONRPC: "2.0",
		ID:      request.ID,
		Result: registerResult{
			HeartbeatIntervalMS: heartbeatInterval.Milliseconds(),
		},
	}); err != nil {
		g.registry.remove(a.AgentID, session)
		return nil, fmt.Errorf("send registration response: %w", err)
	}

	slog.Info("agent connected", "agent_id", a.AgentID, "tags", a.Tags)
	return a, nil
}

func decodeJSON(w http.ResponseWriter, req *http.Request, value any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, req.Body, maxRequestBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain one JSON object")
	}
	return nil
}

func writeAPIError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, wireapi.ErrorResponse{Error: wireapi.Error{
		Code:    code,
		Message: message,
	}})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		slog.Warn("write response failed", "error", err)
	}
}
