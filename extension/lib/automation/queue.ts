import { throwIfAborted } from "./types";

const tabTails = new Map<number, Promise<void>>();

export async function runInTabQueue<T>(
  tabId: number,
  signal: AbortSignal,
  task: () => Promise<T>,
): Promise<T> {
  const previous = tabTails.get(tabId) ?? Promise.resolve();
  let release!: () => void;
  const current = new Promise<void>((resolve) => {
    release = resolve;
  });
  const tail = previous.then(() => current);
  tabTails.set(tabId, tail);

  try {
    await previous;
    throwIfAborted(signal);
    return await task();
  } finally {
    release();
    if (tabTails.get(tabId) === tail) tabTails.delete(tabId);
  }
}
