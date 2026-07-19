export const GATEWAY_CONFIG_KEY = "gatewayConfig";

export type GatewayProtocol = "ws" | "wss";

export type GatewayConfig = {
  protocol: GatewayProtocol;
  host: string;
  port?: number;
};

export type GatewayConfigValidation =
  | { config: GatewayConfig }
  | { error: "protocol" | "host" | "port" };

export function validateGatewayConfig(value: unknown): GatewayConfigValidation {
  if (!value || typeof value !== "object") return { error: "protocol" };

  const candidate = value as Partial<GatewayConfig>;
  const protocol = candidate.protocol;
  const host = typeof candidate.host === "string" ? candidate.host.trim() : "";
  const port = candidate.port;

  if (protocol !== "ws" && protocol !== "wss") return { error: "protocol" };
  if (!host || host.includes("://") || /[/@?#]/.test(host)) {
    return { error: "host" };
  }
  if (protocol === "ws" && port === undefined) return { error: "port" };
  if (
    port !== undefined &&
    (!Number.isInteger(port) || port < 1 || port > 65535)
  ) {
    return { error: "port" };
  }

  const config = { protocol, host, port };
  try {
    createGatewayUrl(config);
    return { config };
  } catch {
    return { error: "host" };
  }
}

export function normalizeGatewayConfig(value: unknown): GatewayConfig | undefined {
  const result = validateGatewayConfig(value);
  return "config" in result ? result.config : undefined;
}

export function createGatewayUrl(config: GatewayConfig): string {
  const host = config.host.includes(":") && !config.host.startsWith("[")
    ? `[${config.host}]`
    : config.host;
  const port = config.port ?? 443;
  return new URL(`${config.protocol}://${host}:${port}/agent`).toString();
}
