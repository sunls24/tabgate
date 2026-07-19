package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

var errSessionClosed = errors.New("agent session closed")

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      string `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

type remoteRPCError struct {
	Code    int
	Message string
	Data    json.RawMessage
}

func (e *remoteRPCError) Error() string {
	return fmt.Sprintf("agent RPC error %d: %s", e.Code, e.Message)
}

type rpcCallResult struct {
	message rpcMessage
	err     error
}

type agentSession struct {
	conn      *websocket.Conn
	writeMu   sync.Mutex
	pendingMu sync.Mutex
	pending   map[string]chan rpcCallResult
	sequence  atomic.Uint64
	closeOnce sync.Once
}

func newAgentSession(conn *websocket.Conn) *agentSession {
	return &agentSession{
		conn:    conn,
		pending: make(map[string]chan rpcCallResult),
	}
}

func (s *agentSession) write(ctx context.Context, value any) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return wsjson.Write(ctx, s.conn, value)
}

func (s *agentSession) call(ctx context.Context, method string, params, result any) error {
	id := fmt.Sprintf("gw:%d", s.sequence.Add(1))
	responseCh := make(chan rpcCallResult, 1)

	s.pendingMu.Lock()
	s.pending[id] = responseCh
	s.pendingMu.Unlock()
	defer s.removePending(id)

	if err := s.write(ctx, rpcRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	}); err != nil {
		return err
	}

	select {
	case <-ctx.Done():
		s.cancel(id)
		return ctx.Err()
	case response := <-responseCh:
		if response.err != nil {
			return response.err
		}
		if response.message.Error != nil {
			return &remoteRPCError{
				Code:    response.message.Error.Code,
				Message: response.message.Error.Message,
				Data:    response.message.Error.Data,
			}
		}
		if result == nil {
			return nil
		}
		if len(response.message.Result) == 0 {
			return errors.New("agent RPC response has no result")
		}
		return json.Unmarshal(response.message.Result, result)
	}
}

func (s *agentSession) cancel(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = s.write(ctx, rpcRequest{
		JSONRPC: "2.0",
		Method:  "rpc.cancel",
		Params:  map[string]string{"id": id},
	})
}

func (s *agentSession) deliver(message rpcMessage) {
	var id string
	if err := json.Unmarshal(message.ID, &id); err != nil || id == "" {
		return
	}

	s.pendingMu.Lock()
	responseCh := s.pending[id]
	delete(s.pending, id)
	s.pendingMu.Unlock()
	if responseCh != nil {
		responseCh <- rpcCallResult{message: message}
	}
}

func (s *agentSession) removePending(id string) {
	s.pendingMu.Lock()
	delete(s.pending, id)
	s.pendingMu.Unlock()
}

func (s *agentSession) failPending(err error) {
	s.pendingMu.Lock()
	pending := s.pending
	s.pending = make(map[string]chan rpcCallResult)
	s.pendingMu.Unlock()

	for _, responseCh := range pending {
		responseCh <- rpcCallResult{err: err}
	}
}

func (s *agentSession) close(code websocket.StatusCode, reason string) {
	s.closeOnce.Do(func() {
		s.failPending(errSessionClosed)
		_ = s.conn.Close(code, reason)
	})
}

func (s *agentSession) closeNow() {
	s.closeOnce.Do(func() {
		s.failPending(errSessionClosed)
		s.conn.CloseNow()
	})
}

func (s *agentSession) replyError(ctx context.Context, id json.RawMessage, code int, message string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	s.reply(ctx, rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &rpcError{Code: code, Message: message},
	})
}

func (s *agentSession) replyResult(ctx context.Context, id json.RawMessage, result any) {
	s.reply(ctx, rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	})
}

func (s *agentSession) reply(ctx context.Context, response rpcResponse) {
	writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = s.write(writeCtx, response)
}
