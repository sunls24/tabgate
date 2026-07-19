export const CONNECTION_STATUS_KEY = "connectionStatus";
export const CONNECTION_ERROR_KEY = "connectionError";

export type ConnectionStatus =
  | "unconfigured"
  | "connecting"
  | "connected"
  | "disconnected";

const CONNECTION_ERROR_CODES = [
  "unreachable",
  "connection_lost",
  "registration_failed",
  "registration_timeout",
  "invalid_registration_response",
  "setup_failed",
] as const;

export type ConnectionErrorCode = (typeof CONNECTION_ERROR_CODES)[number];

export type ConnectionError = {
  code: ConnectionErrorCode;
  message?: string;
};

const CONNECTION_ERROR_CODE_SET: ReadonlySet<string> = new Set(
  CONNECTION_ERROR_CODES,
);

export function createConnectionError(
  code: ConnectionErrorCode,
  message?: string,
): ConnectionError {
  const normalizedMessage = message?.trim().slice(0, 200);
  return normalizedMessage ? { code, message: normalizedMessage } : { code };
}

export function normalizeConnectionError(
  value: unknown,
): ConnectionError | undefined {
  if (!value || typeof value !== "object") return undefined;
  const candidate = value as { code?: unknown; message?: unknown };
  if (
    typeof candidate.code !== "string" ||
    !CONNECTION_ERROR_CODE_SET.has(candidate.code)
  ) {
    return undefined;
  }
  return createConnectionError(
    candidate.code as ConnectionErrorCode,
    typeof candidate.message === "string" ? candidate.message : undefined,
  );
}

export function describeConnectionError(error: ConnectionError): string {
  switch (error.code) {
    case "unreachable":
      return "无法连接到 Gateway，正在自动重试。";
    case "connection_lost":
      return error.message
        ? `与 Gateway 的连接已断开（${error.message}），正在自动重试。`
        : "与 Gateway 的连接已断开，正在自动重试。";
    case "registration_failed":
      return error.message
        ? `Gateway 拒绝注册：${error.message}，正在自动重试。`
        : "Gateway 拒绝注册，正在自动重试。";
    case "registration_timeout":
      return "Gateway 注册超时，正在自动重试。";
    case "invalid_registration_response":
      return "Gateway 返回了无效的注册响应，正在自动重试。";
    case "setup_failed":
      return "扩展初始化连接失败，正在自动重试。";
  }
}
