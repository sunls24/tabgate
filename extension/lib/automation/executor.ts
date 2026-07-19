import { executeActions } from "./page";
import { runInTabQueue } from "./queue";
import { closeTab, createTab, listTabs, parseCloseTabParams } from "./tabs";

export type AutomationHandler = (
  params: unknown,
  signal: AbortSignal,
) => Promise<unknown>;

const automationHandlers = new Map<string, AutomationHandler>([
  ["browser.tabs.list", async () => listTabs()],
  ["browser.tabs.create", (params) => createTab(params)],
  [
    "browser.tabs.close",
    async (params, signal) => {
      const tabId = parseCloseTabParams(params);
      await runInTabQueue(tabId, signal, () => closeTab(tabId));
      return {};
    },
  ],
  ["page.execute", (params, signal) => executeActions(params, signal)],
]);

export function getAutomationHandler(
  method: string,
): AutomationHandler | undefined {
  return automationHandlers.get(method);
}
