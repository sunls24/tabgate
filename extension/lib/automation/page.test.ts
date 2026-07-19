/// <reference types="bun" />

import { describe, expect, test } from "bun:test";
import { executeSteps, parseExecuteParams } from "./page";
import type { ActionStep } from "./types";

describe("page execution params", () => {
  test("normalizes a valid batch", () => {
    const params = parseExecuteParams({
      tabId: 42,
      steps: [
        { id: "open", action: "navigate", url: "https://example.com" },
        { id: "fill", action: "fill", selector: "#keyword", value: "TabGate" },
        { id: "read", action: "text", selector: "#result", timeoutMs: 2_000 },
        {
          id: "extract",
          action: "extract",
          selector: ".result",
          fields: [
            { name: "title", selector: "h3" },
            { name: "url", selector: "a", attribute: "href" },
          ],
        },
      ],
    });

    expect(params.tabId).toBe(42);
    expect(params.timeoutMs).toBe(60_000);
    expect(params.steps.map((step) => step.timeoutMs)).toEqual([
      30_000,
      10_000,
      2_000,
      10_000,
    ]);
  });

  test("rejects duplicate IDs and unsupported URLs", () => {
    expect(() =>
      parseExecuteParams({
        tabId: 1,
        steps: [
          { id: "same", action: "click", selector: "#a" },
          { id: "same", action: "text", selector: "#b" },
        ],
      }),
    ).toThrow("Duplicate step ID");

    expect(() =>
      parseExecuteParams({
        tabId: 1,
        steps: [{ action: "navigate", url: "javascript:alert(1)" }],
      }),
    ).toThrow("http or https URL");
  });

  test("rejects invalid extract fields", () => {
    expect(() =>
      parseExecuteParams({
        tabId: 1,
        steps: [{ action: "extract", selector: ".item", fields: [] }],
      }),
    ).toThrow("extract fields");

    expect(() =>
      parseExecuteParams({
        tabId: 1,
        steps: [
          {
            action: "extract",
            selector: ".item",
            fields: [
              { name: "title", selector: "h3" },
              { name: "title", selector: "a" },
            ],
          },
        ],
      }),
    ).toThrow("Duplicate extract field");
  });

  test("rejects empty and oversized batches", () => {
    expect(() => parseExecuteParams({ tabId: 1, steps: [] })).toThrow(
      "between 1 and 32",
    );
    expect(() =>
      parseExecuteParams({
        tabId: 1,
        steps: Array.from({ length: 33 }, () => ({
          action: "click",
          selector: "button",
        })),
      }),
    ).toThrow("between 1 and 32");
  });
});

test("executes steps in order and returns text", async () => {
  const commands: string[] = [];
  const context = {
    tabId: 42,
    async command<T extends object>(method: string): Promise<T> {
      commands.push(method);
      if (method === "Runtime.evaluate") {
        return {
          result: { value: { status: "ready", text: "done" } },
        } as T;
      }
      return {} as T;
    },
  };
  const steps: ActionStep[] = [
    { id: "click", action: "click", selector: "#submit", timeoutMs: 1_000 },
    { id: "read", action: "text", selector: "#result", timeoutMs: 1_000 },
  ];

  const result = await executeSteps(
    context,
    steps,
    2_000,
    new AbortController().signal,
  );

  expect(result.results).toEqual([{ id: "read", text: "done" }]);
  expect(commands).toEqual([
    "Runtime.evaluate",
    "Input.dispatchMouseEvent",
    "Input.dispatchMouseEvent",
    "Input.dispatchMouseEvent",
    "Runtime.evaluate",
  ]);
});

test("extracts structured item fields", async () => {
  const context = {
    tabId: 42,
    async command<T extends object>(method: string): Promise<T> {
      if (method === "Runtime.evaluate") {
        return {
          result: {
            value: {
              status: "ready",
              extract: {
                items: [
                  {
                    title: "TabGate",
                    url: "https://example.com/tabgate",
                  },
                ],
              },
            },
          },
        } as T;
      }
      return {} as T;
    },
  };

  const result = await executeSteps(
    context,
    [
      {
        id: "results",
        action: "extract",
        selector: ".result",
        fields: [
          { name: "title", selector: "h3" },
          { name: "url", selector: "a", attribute: "href" },
        ],
        timeoutMs: 1_000,
      },
    ],
    2_000,
    new AbortController().signal,
  );

  expect(result.results).toEqual([
    {
      id: "results",
      extract: {
        items: [
          {
            title: "TabGate",
            url: "https://example.com/tabgate",
          },
        ],
      },
    },
  ]);
});

test("stops a batch at the first failed step", async () => {
  let evaluations = 0;
  const context = {
    tabId: 42,
    async command<T extends object>(method: string): Promise<T> {
      if (method === "Runtime.evaluate") {
        evaluations += 1;
        const value =
          evaluations === 1
            ? { status: "ready", text: "first" }
            : { status: "multiple", message: "Selector matched 2 elements" };
        return { result: { value } } as T;
      }
      return {} as T;
    },
  };
  const steps: ActionStep[] = [
    { action: "text", selector: "#first", timeoutMs: 1_000 },
    { id: "failed", action: "click", selector: "button", timeoutMs: 1_000 },
    { action: "text", selector: "#never", timeoutMs: 1_000 },
  ];

  const result = await executeSteps(
    context,
    steps,
    2_000,
    new AbortController().signal,
  );

  expect(result.results).toHaveLength(1);
  expect(result.failure).toEqual({
    stepIndex: 1,
    stepId: "failed",
    action: "click",
    error: {
      code: "selector_not_unique",
      message: "Selector matched 2 elements",
    },
  });
  expect(evaluations).toBe(2);
});

test("verifies the filled value before reporting success", async () => {
  let evaluations = 0;
  const context = {
    tabId: 42,
    async command<T extends object>(method: string): Promise<T> {
      if (method === "Runtime.evaluate") {
        evaluations += 1;
        const value =
          evaluations === 1
            ? { status: "ready" }
            : { status: "ready", value: "TabGate" };
        return { result: { value } } as T;
      }
      return {} as T;
    },
  };

  const result = await executeSteps(
    context,
    [
      {
        id: "fill",
        action: "fill",
        selector: "#keyword",
        value: "TabGate",
        timeoutMs: 1_000,
      },
    ],
    2_000,
    new AbortController().signal,
  );

  expect(result.results).toEqual([]);
  expect(evaluations).toBe(2);
});

test("fails fill when the page rejects the requested value", async () => {
  let evaluations = 0;
  const context = {
    tabId: 42,
    async command<T extends object>(method: string): Promise<T> {
      if (method === "Runtime.evaluate") {
        evaluations += 1;
        const value =
          evaluations === 1
            ? { status: "ready" }
            : { status: "ready", value: "" };
        return { result: { value } } as T;
      }
      return {} as T;
    },
  };

  const result = await executeSteps(
    context,
    [
      {
        id: "fill",
        action: "fill",
        selector: "#keyword",
        value: "blocked",
        timeoutMs: 50,
      },
    ],
    1_000,
    new AbortController().signal,
  );

  expect(result.failure).toEqual({
    stepIndex: 0,
    stepId: "fill",
    action: "fill",
    error: {
      code: "element_not_actionable",
      message: "Element value did not match the requested fill value",
    },
  });
  expect(evaluations).toBe(2);
});
