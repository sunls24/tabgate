import { browser } from "wxt/browser";
import { getAutomationHandler } from "../lib/automation/executor";
import {
  asAutomationError,
  isAbortError,
  isRecord,
} from "../lib/automation/types";
import {
  CONNECTION_ERROR_KEY,
  CONNECTION_STATUS_KEY,
  createConnectionError,
  type ConnectionError,
  type ConnectionStatus,
} from "../lib/connection-status";
import {
  createGatewayUrl,
  GATEWAY_CONFIG_KEY,
  normalizeGatewayConfig,
  type GatewayConfig,
} from "../lib/gateway-config";
import {
  isRpcResponseFor,
  parseRegisterResult,
  parseRpcMessage,
  type RpcMessage,
} from "../lib/rpc";
import {
  AGENT_TAGS_KEY,
  normalizeAgentTags,
  sameTags,
} from "../lib/tags";

const REGISTER_TIMEOUT_MS = 10_000;
const RECONNECT_DELAYS_MS = [1_000, 2_000, 5_000, 10_000, 30_000];
const WATCHDOG_ALARM = "connection-watchdog";
const CONNECTED_ACTION_ICONS = {
  16: "icons/icon-connected-16.png",
  32: "icons/icon-connected-32.png",
};
const DISCONNECTED_ACTION_ICONS = {
  16: "icons/icon-16.png",
  32: "icons/icon-32.png",
};
const socketErrors = new WeakMap<WebSocket, ConnectionError>();

let gatewayUrl: string | undefined;
let gatewayConfig: GatewayConfig | undefined;
let agentTags: string[] = [];
let settingsInitialized = false;
let settingsReloadPending = false;
let settingsApplication: Promise<void> | undefined;
let configurationVersion = 0;
let socket: WebSocket | undefined;
let registered = false;
let connectPromise: Promise<void> | undefined;
let connectionStateApplication = Promise.resolve();
let heartbeatTimer: ReturnType<typeof setInterval> | undefined;
let registerTimeoutTimer: ReturnType<typeof setTimeout> | undefined;
let reconnectTimer: ReturnType<typeof setTimeout> | undefined;
let reconnectAttempt = 0;
let requestSequence = 0;
let registerRequestID: string | undefined;
const inFlightRequests = new Map<string, AbortController>();

export default defineBackground(() => {
  browser.alarms.onAlarm.addListener((alarm) => {
    if (alarm.name === WATCHDOG_ALARM) void connect();
  });

  browser.storage.onChanged.addListener((changes, areaName) => {
    if (areaName !== "local") return;
    const configChange = changes[GATEWAY_CONFIG_KEY];
    const tagsChange = changes[AGENT_TAGS_KEY];
    if (!configChange && !tagsChange) return;
    void reloadConnectionSettings();
  });

  void reloadConnectionSettings();
});

function reloadConnectionSettings(): Promise<void> {
  settingsReloadPending = true;
  if (!settingsApplication) {
    settingsApplication = applyPendingConnectionSettings()
      .catch((error: unknown) => {
        console.warn("[tabgate] applying connection settings failed", error);
      })
      .finally(() => {
        settingsApplication = undefined;
        if (settingsReloadPending) void reloadConnectionSettings();
      });
  }
  return settingsApplication;
}

async function applyPendingConnectionSettings(): Promise<void> {
  while (settingsReloadPending) {
    settingsReloadPending = false;
    const stored = await browser.storage.local.get([
      GATEWAY_CONFIG_KEY,
      AGENT_TAGS_KEY,
    ]);
    if (settingsReloadPending) continue;

    const nextGatewayConfig = normalizeGatewayConfig(stored[GATEWAY_CONFIG_KEY]);
    const nextAgentTags = normalizeAgentTags(stored[AGENT_TAGS_KEY]);
    const gatewayChanged =
      !settingsInitialized ||
      !sameGatewayConfig(gatewayConfig, nextGatewayConfig);
    const tagsChanged =
      settingsInitialized && !sameTags(agentTags, nextAgentTags);

    gatewayConfig = nextGatewayConfig;
    agentTags = nextAgentTags;
    settingsInitialized = true;

    if (gatewayChanged) {
      configurationVersion += 1;
      await applyCurrentConnectionSettings();
    } else if (tagsChanged) {
      updateAgentTags();
    }
  }
}

async function applyCurrentConnectionSettings(): Promise<void> {
  gatewayUrl = gatewayConfig ? createGatewayUrl(gatewayConfig) : undefined;
  reconnectAttempt = 0;
  clearReconnectTimer();
  clearRegisterTimeout();
  stopHeartbeat();

  const currentSocket = socket;
  socket = undefined;
  registered = false;
  abortInFlightRequests();
  currentSocket?.close(1000, "Gateway configuration changed");

  if (!gatewayUrl) {
    await browser.alarms.clear(WATCHDOG_ALARM);
    await setConnectionState("unconfigured");
    return;
  }

  await browser.alarms.create(WATCHDOG_ALARM, { periodInMinutes: 1 });
  await connect();
}

function connect(): Promise<void> {
  if (!gatewayUrl) return Promise.resolve();
  if (
    socket?.readyState === WebSocket.OPEN ||
    socket?.readyState === WebSocket.CONNECTING
  ) {
    return Promise.resolve();
  }
  if (connectPromise) return connectPromise.then(() => connect());

  const url = gatewayUrl;
  const version = configurationVersion;
  connectPromise = openSocket(url, version)
    .catch((error: unknown) => {
      if (version !== configurationVersion) return;
      console.warn("[tabgate] connection setup failed", error);
      void setConnectionState(
        "disconnected",
        createConnectionError("setup_failed"),
      );
      scheduleReconnect();
    })
    .finally(() => {
      connectPromise = undefined;
    });
  return connectPromise;
}

async function openSocket(url: string, version: number): Promise<void> {
  await setConnectionState("connecting");
  const agentId = await getOrCreateAgentID();
  if (version !== configurationVersion || url !== gatewayUrl) return;

  const nextSocket = new WebSocket(url);
  registered = false;
  socket = nextSocket;

  nextSocket.addEventListener("open", () => {
    if (socket !== nextSocket) return;

    registerRequestID = `ext:${++requestSequence}`;
    send(
      {
        jsonrpc: "2.0",
        id: registerRequestID,
        method: "agent.register",
        params: {
          agentId,
          tags: agentTags,
        },
      },
      nextSocket,
    );
    startRegisterTimeout(nextSocket, registerRequestID);
  });

  nextSocket.addEventListener("message", (event) => {
    if (socket === nextSocket) handleMessage(String(event.data), nextSocket);
  });

  nextSocket.addEventListener("close", (event) => {
    if (socket !== nextSocket) return;
    const wasRegistered = registered;
    socket = undefined;
    registered = false;
    abortInFlightRequests();
    clearRegisterTimeout();
    registerRequestID = undefined;
    stopHeartbeat();
    const error =
      socketErrors.get(nextSocket) ??
      (event.reason === "Registration timeout"
        ? createConnectionError("registration_timeout")
        : wasRegistered
          ? createConnectionError("connection_lost", event.reason)
          : event.reason
            ? createConnectionError("registration_failed", event.reason)
            : createConnectionError("unreachable"));
    void setConnectionState("disconnected", error);
    scheduleReconnect();
  });

  nextSocket.addEventListener("error", () => {
    if (!socketErrors.has(nextSocket)) {
      socketErrors.set(
        nextSocket,
        createConnectionError(registered ? "connection_lost" : "unreachable"),
      );
    }
    nextSocket.close();
  });
}

function handleMessage(data: string, target: WebSocket): void {
  const message = parseRpcMessage(data);
  if (!message) {
    handleInvalidGatewayMessage(target);
    return;
  }

  if (registerRequestID) {
    if (!isRpcResponseFor(message, registerRequestID)) {
      handleInvalidGatewayMessage(target);
      return;
    }

    if (message.error) {
      clearRegisterTimeout();
      registerRequestID = undefined;
      console.warn("[tabgate] registration failed", message.error.message);
      socketErrors.set(
        target,
        createConnectionError("registration_failed", message.error.message),
      );
      target.close();
      return;
    }

    const result = parseRegisterResult(message.result);
    if (!result) {
      handleInvalidGatewayMessage(target);
      return;
    }

    clearRegisterTimeout();
    registerRequestID = undefined;
    reconnectAttempt = 0;
    registered = true;
    updateAgentTags();
    void setConnectionState("connected");
    startHeartbeat(result.heartbeatIntervalMs);
    console.info("[tabgate] connected to gateway");
    return;
  }

  if (message.method === "rpc.cancel") {
    cancelInFlightRequest(message.params);
    return;
  }

  if (message.method && message.id) {
    void handleGatewayRequest(message, target);
  }
}

function handleInvalidGatewayMessage(target: WebSocket): void {
  if (!registerRequestID) {
    console.warn("[tabgate] ignored invalid message from gateway");
    return;
  }
  console.warn("[tabgate] invalid registration response");
  clearRegisterTimeout();
  registerRequestID = undefined;
  socketErrors.set(
    target,
    createConnectionError("invalid_registration_response"),
  );
  target.close(1008, "Invalid registration response");
}

function updateAgentTags(): void {
  if (!registered || socket?.readyState !== WebSocket.OPEN) return;
  send({
    jsonrpc: "2.0",
    method: "agent.tags.update",
    params: { tags: agentTags },
  });
}

function sameGatewayConfig(
  left: GatewayConfig | undefined,
  right: GatewayConfig | undefined,
): boolean {
  return (
    left?.protocol === right?.protocol &&
    left?.host === right?.host &&
    left?.port === right?.port
  );
}

async function handleGatewayRequest(
  message: RpcMessage,
  target: WebSocket,
): Promise<void> {
  const id = message.id!;
  const method = message.method!;
  const handler = getAutomationHandler(method);
  if (!handler) {
    send(
      {
        jsonrpc: "2.0",
        id,
        error: { code: -32601, message: "Method not found" },
      },
      target,
    );
    return;
  }

  const controller = new AbortController();
  inFlightRequests.set(id, controller);
  try {
    const result = await handler(message.params, controller.signal);
    if (socket !== target) return;
    send(
      {
        jsonrpc: "2.0",
        id,
        result,
      },
      target,
    );
  } catch (error) {
    if (socket !== target) return;
    const actionError = isAbortError(error)
      ? { code: "request_canceled", message: "Request canceled" }
      : asAutomationError(error);
    send(
      {
        jsonrpc: "2.0",
        id,
        error: {
          code: actionError.code === "invalid_argument" ? -32602 : -32000,
          message: actionError.message,
          data: { code: actionError.code },
        },
      },
      target,
    );
  } finally {
    if (inFlightRequests.get(id) === controller) {
      inFlightRequests.delete(id);
    }
  }
}

function cancelInFlightRequest(params: unknown): void {
  if (!isRecord(params) || typeof params.id !== "string") return;
  inFlightRequests.get(params.id)?.abort();
}

function abortInFlightRequests(): void {
  for (const controller of inFlightRequests.values()) controller.abort();
  inFlightRequests.clear();
}

function startRegisterTimeout(target: WebSocket, requestID: string): void {
  clearRegisterTimeout();
  registerTimeoutTimer = setTimeout(() => {
    registerTimeoutTimer = undefined;
    if (socket === target && registerRequestID === requestID) {
      socketErrors.set(target, createConnectionError("registration_timeout"));
      target.close(1008, "Registration timeout");
    }
  }, REGISTER_TIMEOUT_MS);
}

function clearRegisterTimeout(): void {
  if (registerTimeoutTimer) clearTimeout(registerTimeoutTimer);
  registerTimeoutTimer = undefined;
}

function startHeartbeat(intervalMs: number): void {
  stopHeartbeat();
  heartbeatTimer = setInterval(() => {
    send({
      jsonrpc: "2.0",
      method: "agent.heartbeat",
    });
  }, intervalMs);
}

function stopHeartbeat(): void {
  if (heartbeatTimer) clearInterval(heartbeatTimer);
  heartbeatTimer = undefined;
}

function send(message: RpcMessage, target = socket): void {
  if (target?.readyState === WebSocket.OPEN) {
    target.send(JSON.stringify(message));
  }
}

function scheduleReconnect(): void {
  if (!gatewayUrl || reconnectTimer) return;
  const delay = RECONNECT_DELAYS_MS[
    Math.min(reconnectAttempt, RECONNECT_DELAYS_MS.length - 1)
  ];
  reconnectAttempt += 1;
  reconnectTimer = setTimeout(() => {
    reconnectTimer = undefined;
    void connect();
  }, delay);
}

function clearReconnectTimer(): void {
  if (reconnectTimer) clearTimeout(reconnectTimer);
  reconnectTimer = undefined;
}

async function getOrCreateAgentID(): Promise<string> {
  const stored = await browser.storage.local.get("agentId");
  if (typeof stored.agentId === "string") return stored.agentId;

  const agentId = crypto.randomUUID();
  await browser.storage.local.set({ agentId });
  return agentId;
}

async function setStatus(
  status: ConnectionStatus,
  error: ConnectionError | null,
): Promise<void> {
  await browser.storage.session.set({
    [CONNECTION_STATUS_KEY]: status,
    [CONNECTION_ERROR_KEY]: error,
  });
}

function setConnectionState(
  status: ConnectionStatus,
  error: ConnectionError | null = null,
): Promise<void> {
  connectionStateApplication = connectionStateApplication.then(async () => {
    const results = await Promise.allSettled([
      setStatus(status, error),
      setConnectionIcon(status === "connected"),
    ]);
    const failure = results.find((result) => result.status === "rejected");
    if (failure?.status === "rejected") {
      console.warn("[tabgate] updating connection state failed", failure.reason);
    }
  });
  return connectionStateApplication;
}

async function setConnectionIcon(connected: boolean): Promise<void> {
  await browser.action.setIcon({
    path: connected ? CONNECTED_ACTION_ICONS : DISCONNECTED_ACTION_ICONS,
  });
}
