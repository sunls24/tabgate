/// <reference types="bun" />

import { describe, expect, test } from "bun:test";
import {
  isRpcResponseFor,
  parseRegisterResult,
  parseRpcMessage,
} from "./rpc";

describe("RPC message", () => {
  test("parses a valid response", () => {
    const message = parseRpcMessage(
      JSON.stringify({
        jsonrpc: "2.0",
        id: "ext:1",
        result: { heartbeatIntervalMs: 20_000 },
      }),
    );

    expect(message).toEqual({
      jsonrpc: "2.0",
      id: "ext:1",
      result: { heartbeatIntervalMs: 20_000 },
    });
    expect(isRpcResponseFor(message!, "ext:1")).toBe(true);
    expect(isRpcResponseFor(message!, "ext:2")).toBe(false);
  });

  test("rejects malformed messages", () => {
    expect(parseRpcMessage("{")).toBeUndefined();
    expect(parseRpcMessage("null")).toBeUndefined();
    expect(parseRpcMessage('{"id":"ext:1"}')).toBeUndefined();
    expect(
      parseRpcMessage('{"jsonrpc":"2.0","id":1,"result":{}}'),
    ).toBeUndefined();
    expect(
      parseRpcMessage(
        '{"jsonrpc":"2.0","id":"ext:1","error":{"message":"failed"}}',
      ),
    ).toBeUndefined();
  });
});

describe("registration response", () => {
  test("accepts a valid heartbeat interval", () => {
    expect(
      parseRegisterResult({
        heartbeatIntervalMs: 20_000,
      }),
    ).toEqual({
      heartbeatIntervalMs: 20_000,
    });
  });

  test("rejects missing or unsafe heartbeat intervals", () => {
    expect(parseRegisterResult({})).toBeUndefined();
    expect(
      parseRegisterResult({
        heartbeatIntervalMs: 1_000,
      }),
    ).toBeUndefined();
  });
});
