/// <reference types="bun" />

import { describe, expect, test } from "bun:test";
import {
  createConnectionError,
  describeConnectionError,
  normalizeConnectionError,
} from "./connection-status";

describe("connection error", () => {
  test("normalizes known errors and limits remote messages", () => {
    expect(
      normalizeConnectionError({
        code: "registration_failed",
        message: `  ${"x".repeat(220)}  `,
      }),
    ).toEqual({
      code: "registration_failed",
      message: "x".repeat(200),
    });
  });

  test("rejects unknown errors", () => {
    expect(normalizeConnectionError({ code: "unknown" })).toBeUndefined();
  });

  test("describes detailed registration failures", () => {
    expect(
      describeConnectionError(
        createConnectionError("registration_failed", "Invalid tags"),
      ),
    ).toBe("Gateway 拒绝注册：Invalid tags，正在自动重试。");
  });
});
