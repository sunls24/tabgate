const MIN_HEARTBEAT_INTERVAL_MS = 5_000;
const MAX_HEARTBEAT_INTERVAL_MS = 300_000;

export type RpcMessage = {
  jsonrpc: "2.0";
  id?: string;
  method?: string;
  params?: unknown;
  result?: unknown;
  error?: { code: number; message: string; data?: { code: string } };
};

export type RegisterResult = {
  heartbeatIntervalMs: number;
};

export function parseRpcMessage(data: string): RpcMessage | undefined {
  let value: unknown;
  try {
    value = JSON.parse(data);
  } catch {
    return undefined;
  }
  if (!isRecord(value) || value.jsonrpc !== "2.0") return undefined;
  if (value.id !== undefined && typeof value.id !== "string") return undefined;
  if (value.method !== undefined && typeof value.method !== "string") {
    return undefined;
  }
  if (
    value.error !== undefined &&
    (!isRecord(value.error) ||
      !Number.isInteger(value.error.code) ||
      typeof value.error.message !== "string")
  ) {
    return undefined;
  }
  return value as RpcMessage;
}

export function isRpcResponseFor(
  message: RpcMessage,
  requestID: string,
): boolean {
  return message.id === requestID && message.method === undefined;
}

export function parseRegisterResult(value: unknown): RegisterResult | undefined {
  if (!isRecord(value)) return undefined;

  const candidate = value as Partial<RegisterResult>;
  if (
    !Number.isInteger(candidate.heartbeatIntervalMs) ||
    candidate.heartbeatIntervalMs! < MIN_HEARTBEAT_INTERVAL_MS ||
    candidate.heartbeatIntervalMs! > MAX_HEARTBEAT_INTERVAL_MS
  ) {
    return undefined;
  }
  return {
    heartbeatIntervalMs: candidate.heartbeatIntervalMs!,
  };
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === "object" && !Array.isArray(value);
}
