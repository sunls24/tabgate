import { browser } from "wxt/browser";
import {
  CONNECTION_ERROR_KEY,
  CONNECTION_STATUS_KEY,
  describeConnectionError,
  normalizeConnectionError,
  type ConnectionError,
  type ConnectionStatus,
} from "../../lib/connection-status";
import {
  GATEWAY_CONFIG_KEY,
  normalizeGatewayConfig,
  type GatewayConfig,
  validateGatewayConfig,
} from "../../lib/gateway-config";
import {
  AGENT_TAGS_KEY,
  MAX_AGENT_TAGS,
  normalizeAgentTags,
  normalizeTagKey,
  sameTags,
} from "../../lib/tags";

const form = document.querySelector<HTMLFormElement>("#gateway-form")!;
const protocolSelect =
  document.querySelector<HTMLSelectElement>("#gateway-protocol")!;
const hostInput = document.querySelector<HTMLInputElement>("#gateway-host")!;
const portInput = document.querySelector<HTMLInputElement>("#gateway-port")!;
const error = document.querySelector<HTMLElement>("#gateway-error")!;
const clearButton = document.querySelector<HTMLButtonElement>("#clear-button")!;
const status = document.querySelector<HTMLElement>(".status")!;
const statusText = document.querySelector<HTMLElement>("#status-text")!;
const connectionError =
  document.querySelector<HTMLElement>("#connection-error")!;
const tagForm = document.querySelector<HTMLFormElement>("#tag-form")!;
const tagInput = document.querySelector<HTMLInputElement>("#tag-input")!;
const selectedTagsElement =
  document.querySelector<HTMLElement>("#selected-tags")!;
const emptyTagsElement = document.querySelector<HTMLElement>("#empty-tags")!;
const tagError = document.querySelector<HTMLElement>("#tag-error")!;

let selectedTags: string[] = [];
let currentStatus: ConnectionStatus = "unconfigured";
let currentConnectionError: ConnectionError | undefined;

void initialize();

form.addEventListener("submit", async (event) => {
  event.preventDefault();
  const gatewayConfig = readGatewayConfig();
  if (!gatewayConfig) {
    return;
  }

  showError("");
  await browser.storage.local.set({ [GATEWAY_CONFIG_KEY]: gatewayConfig });
});

clearButton.addEventListener("click", async () => {
  showError("");
  protocolSelect.value = "";
  hostInput.value = "";
  portInput.value = "";
  await browser.storage.local.remove(GATEWAY_CONFIG_KEY);
  protocolSelect.focus();
});

tagForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  const tag = normalizeTagKey(tagInput.value);
  if (!tag) {
    showTagError("请输入有效的标签");
    tagInput.focus();
    return;
  }
  if (selectedTags.includes(tag)) {
    showTagError("该标签已经存在");
    tagInput.select();
    return;
  }
  if (selectedTags.length >= MAX_AGENT_TAGS) {
    showTagError(`最多添加 ${MAX_AGENT_TAGS} 个标签`);
    return;
  }

  showTagError("");
  tagInput.value = "";
  await saveTags([...selectedTags, tag]);
  tagInput.focus();
});

browser.storage.onChanged.addListener((changes, areaName) => {
  if (areaName === "local" && changes[GATEWAY_CONFIG_KEY]) {
    renderGatewayConfig(changes[GATEWAY_CONFIG_KEY].newValue);
  }
  if (areaName === "local" && changes[AGENT_TAGS_KEY]) {
    applyTags(changes[AGENT_TAGS_KEY].newValue);
  }
  if (areaName === "session") {
    if (changes[CONNECTION_STATUS_KEY]) {
      currentStatus = changes[CONNECTION_STATUS_KEY]
        .newValue as ConnectionStatus;
    }
    if (changes[CONNECTION_ERROR_KEY]) {
      currentConnectionError = normalizeConnectionError(
        changes[CONNECTION_ERROR_KEY].newValue,
      );
    }
    renderConnectionState();
  }
});

async function initialize(): Promise<void> {
  const [local, session] = await Promise.all([
    browser.storage.local.get([GATEWAY_CONFIG_KEY, AGENT_TAGS_KEY]),
    browser.storage.session.get([
      CONNECTION_STATUS_KEY,
      CONNECTION_ERROR_KEY,
    ]),
  ]);
  const hasGatewayConfig = renderGatewayConfig(local[GATEWAY_CONFIG_KEY]);
  currentStatus =
    (session[CONNECTION_STATUS_KEY] as ConnectionStatus | undefined) ??
    (hasGatewayConfig ? "disconnected" : "unconfigured");
  currentConnectionError = normalizeConnectionError(
    session[CONNECTION_ERROR_KEY],
  );
  renderConnectionState();
  selectedTags = normalizeAgentTags(local[AGENT_TAGS_KEY]);
  renderTags();
}

function readGatewayConfig(): GatewayConfig | undefined {
  const protocol = protocolSelect.value;
  const host = hostInput.value.trim();
  const portValue = portInput.value.trim();
  const port = portValue ? Number(portValue) : undefined;
  const result = validateGatewayConfig({ protocol, host, port });
  if ("error" in result) {
    const errors = {
      protocol: ["请选择 ws 或 wss 协议", protocolSelect],
      host: ["请输入有效的地址", hostInput],
      port: ["请输入有效的端口", portInput],
    } as const;
    const [message, input] = errors[result.error];
    showError(message);
    input.focus();
    return undefined;
  }
  return result.config;
}

function renderGatewayConfig(value: unknown): boolean {
  const config = normalizeGatewayConfig(value);
  if (!config) {
    clearButton.hidden = true;
    return false;
  }

  protocolSelect.value = config.protocol;
  hostInput.value = config.host.replace(/^\[|\]$/g, "");
  portInput.value = config.port?.toString() ?? "";
  clearButton.hidden = false;
  return true;
}

function renderConnectionState(): void {
  const labels: Record<ConnectionStatus, string> = {
    unconfigured: "未配置",
    connecting: "连接中",
    connected: "已连接",
    disconnected: "未连接",
  };
  status.dataset.state = currentStatus;
  statusText.textContent = labels[currentStatus];
  connectionError.textContent =
    currentStatus === "disconnected" && currentConnectionError
      ? describeConnectionError(currentConnectionError)
      : "";
}

function showError(message: string): void {
  error.textContent = message;
}

function renderTags(): void {
  selectedTagsElement.replaceChildren(
    ...selectedTags.map((tag) => {
      const item = document.createElement("span");
      item.className =
        "inline-flex min-h-7 items-center gap-1 rounded-full bg-slate-100 py-1 pl-2.5 pr-1 text-xs font-medium text-slate-700";

      const label = document.createElement("span");
      label.textContent = tag;
      const removeButton = document.createElement("button");
      removeButton.className =
        "inline-flex size-5 cursor-pointer items-center justify-center rounded-full text-slate-500 transition-colors duration-150 ease-out hover:bg-slate-200 hover:text-slate-800 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-slate-400 motion-reduce:transition-none";
      removeButton.type = "button";
      removeButton.textContent = "×";
      removeButton.setAttribute("aria-label", `移除标签 ${tag}`);
      removeButton.addEventListener("click", () => void removeTag(tag));
      item.append(label, removeButton);
      return item;
    }),
  );
  emptyTagsElement.hidden = selectedTags.length > 0;
  selectedTagsElement.hidden = selectedTags.length === 0;
}

async function removeTag(tag: string): Promise<void> {
  showTagError("");
  await saveTags(selectedTags.filter((value) => value !== tag));
}

async function saveTags(tags: string[]): Promise<void> {
  const nextTags = normalizeAgentTags(tags);
  applyTags(nextTags);
  await browser.storage.local.set({
    [AGENT_TAGS_KEY]: nextTags,
  });
}

function applyTags(value: unknown): void {
  const nextTags = normalizeAgentTags(value);
  if (sameTags(selectedTags, nextTags)) return;
  selectedTags = nextTags;
  renderTags();
}

function showTagError(message: string): void {
  tagError.textContent = message;
}
