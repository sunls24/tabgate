import { browser } from "wxt/browser";
import { AutomationError, isRecord, type TabInfo } from "./types";

export async function listTabs(): Promise<{ tabs: TabInfo[] }> {
  const tabs = await browser.tabs.query({});
  return { tabs: tabs.filter(hasTabID).map(toTabInfo) };
}

export async function createTab(params: unknown): Promise<{ tab: TabInfo }> {
  if (!isRecord(params) || typeof params.active !== "boolean") {
    throw new AutomationError("invalid_argument", "active must be a boolean");
  }
  const tab = await browser.tabs.create({
    active: params.active,
    url: "about:blank",
  });
  if (!hasTabID(tab)) {
    throw new AutomationError("agent_command_failed", "Chrome did not return a tab ID");
  }
  return { tab: toTabInfo(tab) };
}

export function parseCloseTabParams(params: unknown): number {
  if (!isRecord(params) || !Number.isInteger(params.tabId) || Number(params.tabId) < 0) {
    throw new AutomationError("invalid_argument", "tabId must be a non-negative integer");
  }
  return Number(params.tabId);
}

export async function closeTab(tabId: number): Promise<void> {
  await getTabInfo(tabId);
  await browser.tabs.remove(tabId);
}

export async function getTabInfo(tabId: number): Promise<TabInfo> {
  try {
    return toTabInfo(await browser.tabs.get(tabId));
  } catch {
    throw new AutomationError("tab_not_found", `Tab ${tabId} does not exist`);
  }
}

function hasTabID(tab: Browser.tabs.Tab): tab is Browser.tabs.Tab & { id: number } {
  return typeof tab.id === "number";
}

function toTabInfo(tab: Browser.tabs.Tab & { id?: number }): TabInfo {
  return {
    id: tab.id!,
    windowId: tab.windowId,
    index: tab.index,
    url: tab.pendingUrl ?? tab.url ?? "",
    title: tab.title ?? "",
    active: tab.active,
    pinned: tab.pinned,
    status: tab.status ?? "",
    controllable: isControllableURL(tab.pendingUrl ?? tab.url ?? ""),
  };
}

function isControllableURL(value: string): boolean {
  if (value === "about:blank") return true;
  try {
    const url = new URL(value);
    return url.protocol === "http:" || url.protocol === "https:";
  } catch {
    return false;
  }
}
