/// <reference types="bun" />

import { describe, expect, test } from "bun:test";
import {
  createGatewayUrl,
  normalizeGatewayConfig,
  validateGatewayConfig,
} from "./gateway-config";

describe("gateway config", () => {
  test("keeps ws protocol", () => {
    expect(
      createGatewayUrl({ protocol: "ws", host: "127.0.0.1", port: 8787 }),
    ).toBe("ws://127.0.0.1:8787/agent");
  });

  test("uses port 443 when wss port is empty", () => {
    expect(createGatewayUrl({ protocol: "wss", host: "example.com" })).toBe(
      "wss://example.com/agent",
    );
  });

  test("requires a port for ws", () => {
    expect(normalizeGatewayConfig({ protocol: "ws", host: "127.0.0.1" })).toBe(
      undefined,
    );
    expect(
      validateGatewayConfig({ protocol: "ws", host: "127.0.0.1" }),
    ).toEqual({ error: "port" });
  });
});
