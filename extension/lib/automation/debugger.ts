import { browser } from "wxt/browser";
import { getTabInfo } from "./tabs";
import { AutomationError, throwIfAborted } from "./types";

export class DebuggerContext {
  private readonly target: Browser.debugger.Debuggee;

  constructor(readonly tabId: number) {
    this.target = { tabId };
  }

  async command<T extends object>(
    method: string,
    params?: Record<string, unknown>,
  ): Promise<T> {
    return (await browser.debugger.sendCommand(
      this.target,
      method,
      params,
    )) as T;
  }
}

export async function withDebugger<T>(
  tabId: number,
  signal: AbortSignal,
  task: (context: DebuggerContext) => Promise<T>,
): Promise<T> {
  const tab = await getTabInfo(tabId);
  if (!tab.controllable) {
    throw new AutomationError("unsupported_page", `Tab ${tabId} cannot be controlled`);
  }
  throwIfAborted(signal);

  const target = { tabId };
  try {
    await browser.debugger.attach(target, "1.3");
  } catch (error) {
    throw new AutomationError(
      "debugger_unavailable",
      error instanceof Error ? error.message : `Cannot attach to tab ${tabId}`,
    );
  }

  try {
    const context = new DebuggerContext(tabId);
    await context.command("Page.enable");
    await context.command("Runtime.enable");
    return await task(context);
  } finally {
    try {
      await browser.debugger.detach(target);
    } catch {
      // The target may already be closed or detached by Chrome.
    }
  }
}
