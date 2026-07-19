/// <reference types="bun" />

import { expect, test } from "bun:test";
import { runInTabQueue } from "./queue";

test("serializes work for the same tab", async () => {
  const events: string[] = [];
  let releaseFirst!: () => void;
  const firstGate = new Promise<void>((resolve) => {
    releaseFirst = resolve;
  });
  const first = runInTabQueue(7, new AbortController().signal, async () => {
    events.push("first:start");
    await firstGate;
    events.push("first:end");
  });
  const second = runInTabQueue(7, new AbortController().signal, async () => {
    events.push("second");
  });

  await Promise.resolve();
  expect(events).toEqual(["first:start"]);
  releaseFirst();
  await Promise.all([first, second]);
  expect(events).toEqual(["first:start", "first:end", "second"]);
});

test("does not run canceled queued work", async () => {
  let releaseFirst!: () => void;
  const firstGate = new Promise<void>((resolve) => {
    releaseFirst = resolve;
  });
  const first = runInTabQueue(8, new AbortController().signal, () => firstGate);
  const controller = new AbortController();
  let ran = false;
  const second = runInTabQueue(8, controller.signal, async () => {
    ran = true;
  });

  controller.abort();
  releaseFirst();
  await first;
  await expect(second).rejects.toThrow("Request canceled");
  expect(ran).toBeFalse();
});
