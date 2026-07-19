import { DebuggerContext, withDebugger } from "./debugger";
import { runInTabQueue } from "./queue";
import { getTabInfo } from "./tabs";
import {
  asAutomationError,
  AutomationError,
  delay,
  isAbortError,
  isRecord,
  MAX_EXTRACT_FIELDS,
  MAX_EXTRACT_ITEMS,
  MAX_EXECUTION_STEPS,
  MAX_EXECUTION_TIMEOUT_MS,
  MAX_SELECTOR_LENGTH,
  MAX_STEP_TIMEOUT_MS,
  MAX_TEXT_LENGTH,
  MAX_VALUE_LENGTH,
  throwIfAborted,
  type ActionResult,
  type ActionStep,
  type ExecuteActionsResult,
  type ExtractField,
  type ExtractResult,
} from "./types";

const DEFAULT_EXECUTION_TIMEOUT_MS = 60_000;
const DEFAULT_ACTION_TIMEOUT_MS = 10_000;
const DEFAULT_NAVIGATION_TIMEOUT_MS = 30_000;
const POLL_INTERVAL_MS = 100;
const FILLABLE_INPUT_TYPES = ["text", "search", "tel", "url", "email", "password"];

type ExecuteParams = {
  tabId: number;
  timeoutMs: number;
  steps: ActionStep[];
};

type PageContext = Pick<DebuggerContext, "tabId" | "command">;

type ProbeResult = {
  status: "ready" | "missing" | "multiple" | "invalid" | "not-actionable";
  message?: string;
  x?: number;
  y?: number;
  text?: string;
};

type FillValueResult = {
  status: "ready" | "missing" | "multiple" | "invalid" | "not-editable";
  message?: string;
  value?: string;
};

type ExtractProbeResult = {
  status: "ready" | "missing" | "invalid" | "too-large";
  message?: string;
  extract?: ExtractResult;
};

type RuntimeEvaluateResult = {
  result?: { value?: unknown; description?: string };
  exceptionDetails?: {
    text?: string;
    exception?: { description?: string };
  };
};

type FrameTreeResult = {
  frameTree: { frame: { loaderId?: string } };
};

export async function executeActions(
  rawParams: unknown,
  signal: AbortSignal,
): Promise<ExecuteActionsResult> {
  const params = parseExecuteParams(rawParams);
  return runInTabQueue(params.tabId, signal, () =>
    withDebugger(params.tabId, signal, (context) =>
      executeSteps(context, params.steps, params.timeoutMs, signal),
    ),
  );
}

export async function executeSteps(
  context: PageContext,
  steps: ActionStep[],
  timeoutMs: number,
  signal: AbortSignal,
): Promise<ExecuteActionsResult> {
  const results: ActionResult[] = [];
  const executionDeadline = Date.now() + timeoutMs;

  for (const [stepIndex, step] of steps.entries()) {
    throwIfAborted(signal);
    const deadline = Math.min(executionDeadline, Date.now() + step.timeoutMs);
    try {
      if (deadline <= Date.now()) {
        throw new AutomationError("command_timeout", "Execution timed out");
      }
      const result = await executeStep(context, step, deadline, signal);
      if (result) results.push(result);
    } catch (error) {
      if (isAbortError(error)) throw error;
      const actionError = asAutomationError(error);
      return {
        results,
        failure: {
          stepIndex,
          stepId: step.id,
          action: step.action,
          error: { code: actionError.code, message: actionError.message },
        },
      };
    }
  }

  return { results };
}

export function parseExecuteParams(value: unknown): ExecuteParams {
  if (!isRecord(value) || !Number.isInteger(value.tabId) || Number(value.tabId) < 0) {
    throw new AutomationError("invalid_argument", "tabId must be a non-negative integer");
  }
  if (!Array.isArray(value.steps) || value.steps.length < 1 || value.steps.length > MAX_EXECUTION_STEPS) {
    throw new AutomationError(
      "invalid_argument",
      `steps must contain between 1 and ${MAX_EXECUTION_STEPS} actions`,
    );
  }

  const timeoutMs = readTimeout(
    value.timeoutMs,
    DEFAULT_EXECUTION_TIMEOUT_MS,
    MAX_EXECUTION_TIMEOUT_MS,
  );
  const steps = value.steps.map(parseStep);
  const IDs = new Set<string>();
  for (const step of steps) {
    if (step.id && IDs.has(step.id)) {
      throw new AutomationError("invalid_argument", `Duplicate step ID: ${step.id}`);
    }
    if (step.id) IDs.add(step.id);
  }
  return { tabId: Number(value.tabId), timeoutMs, steps };
}

function parseStep(value: unknown): ActionStep {
  if (!isRecord(value) || typeof value.action !== "string") {
    throw new AutomationError("invalid_argument", "Each step must contain an action");
  }
  const id = value.id;
  if (id !== undefined && (typeof id !== "string" || id.length === 0 || id.length > 128)) {
    throw new AutomationError("invalid_argument", "Step ID must contain between 1 and 128 characters");
  }

  switch (value.action) {
    case "navigate": {
      if (typeof value.url !== "string" || !isHTTPURL(value.url)) {
        throw new AutomationError("invalid_argument", "navigate requires an http or https URL");
      }
      return {
        id,
        action: "navigate",
        url: value.url,
        timeoutMs: readTimeout(value.timeoutMs, DEFAULT_NAVIGATION_TIMEOUT_MS, MAX_STEP_TIMEOUT_MS),
      };
    }
    case "click":
    case "text": {
      return {
        id,
        action: value.action,
        selector: readSelector(value.selector),
        timeoutMs: readTimeout(value.timeoutMs, DEFAULT_ACTION_TIMEOUT_MS, MAX_STEP_TIMEOUT_MS),
      };
    }
    case "fill": {
      if (typeof value.value !== "string" || value.value.length > MAX_VALUE_LENGTH) {
        throw new AutomationError("invalid_argument", "fill value is too large");
      }
      return {
        id,
        action: "fill",
        selector: readSelector(value.selector),
        value: value.value,
        timeoutMs: readTimeout(value.timeoutMs, DEFAULT_ACTION_TIMEOUT_MS, MAX_STEP_TIMEOUT_MS),
      };
    }
    case "extract": {
      if (
        !Array.isArray(value.fields) ||
        value.fields.length < 1 ||
        value.fields.length > MAX_EXTRACT_FIELDS
      ) {
        throw new AutomationError(
          "invalid_argument",
          `extract fields must contain between 1 and ${MAX_EXTRACT_FIELDS} fields`,
        );
      }
      const fields = value.fields.map(parseExtractField);
      const fieldNames = new Set<string>();
      for (const field of fields) {
        if (fieldNames.has(field.name)) {
          throw new AutomationError("invalid_argument", `Duplicate extract field: ${field.name}`);
        }
        fieldNames.add(field.name);
      }
      return {
        id,
        action: "extract",
        selector: readSelector(value.selector),
        fields,
        timeoutMs: readTimeout(value.timeoutMs, DEFAULT_ACTION_TIMEOUT_MS, MAX_STEP_TIMEOUT_MS),
      };
    }
    default:
      throw new AutomationError("invalid_argument", `Unsupported page action: ${value.action}`);
  }
}

async function executeStep(
  context: PageContext,
  step: ActionStep,
  deadline: number,
  signal: AbortSignal,
): Promise<ActionResult | undefined> {
  switch (step.action) {
    case "navigate":
      return navigate(context, step, deadline, signal);
    case "click":
      await click(context, step, deadline, signal);
      return undefined;
    case "fill":
      await fill(context, step, deadline, signal);
      return undefined;
    case "text":
      return text(context, step, deadline, signal);
    case "extract":
      return extract(context, step, deadline, signal);
  }
}

async function navigate(
  context: PageContext,
  step: ActionStep,
  deadline: number,
  signal: AbortSignal,
): Promise<ActionResult> {
  const response = await context.command<{
    errorText?: string;
    loaderId?: string;
  }>("Page.navigate", { url: step.url! });
  if (response.errorText) {
    throw new AutomationError("navigation_failed", response.errorText);
  }
  await waitForDocument(context, response.loaderId, deadline, signal);
  const tab = await getTabInfo(context.tabId);
  return { id: step.id, tab };
}

async function click(
  context: PageContext,
  step: ActionStep,
  deadline: number,
  signal: AbortSignal,
): Promise<void> {
  const probe = await waitForElement(context, step.selector!, "click", deadline, signal);
  throwIfAborted(signal);
  await context.command("Input.dispatchMouseEvent", {
    type: "mouseMoved",
    x: probe.x!,
    y: probe.y!,
  });
  await context.command("Input.dispatchMouseEvent", {
    type: "mousePressed",
    x: probe.x!,
    y: probe.y!,
    button: "left",
    buttons: 1,
    clickCount: 1,
  });
  await context.command("Input.dispatchMouseEvent", {
    type: "mouseReleased",
    x: probe.x!,
    y: probe.y!,
    button: "left",
    buttons: 0,
    clickCount: 1,
  });
}

async function fill(
  context: PageContext,
  step: ActionStep,
  deadline: number,
  signal: AbortSignal,
): Promise<void> {
  await waitForElement(context, step.selector!, "fill", deadline, signal);
  throwIfAborted(signal);
  await context.command("Input.dispatchKeyEvent", {
    type: "rawKeyDown",
    key: "Backspace",
    code: "Backspace",
    windowsVirtualKeyCode: 8,
    nativeVirtualKeyCode: 8,
  });
  await context.command("Input.dispatchKeyEvent", {
    type: "keyUp",
    key: "Backspace",
    code: "Backspace",
    windowsVirtualKeyCode: 8,
    nativeVirtualKeyCode: 8,
  });
  if (step.value) {
    await context.command("Input.insertText", { text: step.value });
  }
  await waitForFillValue(context, step.selector!, step.value!, deadline, signal);
}

async function text(
  context: PageContext,
  step: ActionStep,
  deadline: number,
  signal: AbortSignal,
): Promise<ActionResult> {
  const probe = await waitForElement(context, step.selector!, "text", deadline, signal);
  const value = probe.text ?? "";
  if (value.length > MAX_TEXT_LENGTH) {
    throw new AutomationError(
      "response_too_large",
      `Element text exceeds ${MAX_TEXT_LENGTH} characters`,
    );
  }
  return { id: step.id, text: value };
}

async function extract(
  context: PageContext,
  step: ActionStep,
  deadline: number,
  signal: AbortSignal,
): Promise<ActionResult> {
  while (Date.now() < deadline) {
    throwIfAborted(signal);
    try {
      const probe = await evaluate<ExtractProbeResult>(
        context,
        `(${extractElements.toString()})(${JSON.stringify(step.selector)}, ${JSON.stringify(step.fields)}, ${MAX_EXTRACT_ITEMS}, ${MAX_TEXT_LENGTH})`,
      );
      switch (probe.status) {
        case "ready":
          return { id: step.id, extract: probe.extract! };
        case "invalid":
          throw new AutomationError("invalid_selector", probe.message ?? "Invalid selector");
        case "too-large":
          throw new AutomationError(
            "response_too_large",
            probe.message ?? "Extracted result is too large",
          );
      }
    } catch (error) {
      if (isAbortError(error) || error instanceof AutomationError) throw error;
    }
    await delay(POLL_INTERVAL_MS, signal);
  }
  throw new AutomationError("selector_timeout", `Selector timed out: ${step.selector}`);
}

async function waitForDocument(
  context: PageContext,
  loaderId: string | undefined,
  deadline: number,
  signal: AbortSignal,
): Promise<void> {
  while (Date.now() < deadline) {
    throwIfAborted(signal);
    try {
      if (loaderId) {
        const frameTree = await context.command<FrameTreeResult>("Page.getFrameTree");
        if (frameTree.frameTree.frame.loaderId !== loaderId) {
          await delay(POLL_INTERVAL_MS, signal);
          continue;
        }
      }
      const state = await evaluate<string>(context, "document.readyState");
      if (state === "interactive" || state === "complete") return;
    } catch {
      // Navigation may replace the execution context between polls.
    }
    await delay(POLL_INTERVAL_MS, signal);
  }
  throw new AutomationError("command_timeout", "Navigation timed out");
}

async function waitForElement(
  context: PageContext,
  selector: string,
  mode: "click" | "fill" | "text",
  deadline: number,
  signal: AbortSignal,
): Promise<ProbeResult> {
  let lastMessage = "Element is not actionable";
  let matched = false;
  while (Date.now() < deadline) {
    throwIfAborted(signal);
    let probe: ProbeResult;
    try {
      probe = await evaluate<ProbeResult>(
        context,
        `(${probeElement.toString()})(${JSON.stringify(selector)}, ${JSON.stringify(mode)}, ${JSON.stringify(FILLABLE_INPUT_TYPES)})`,
      );
    } catch (error) {
      if (isAbortError(error)) throw error;
      await delay(POLL_INTERVAL_MS, signal);
      continue;
    }
    switch (probe.status) {
      case "ready":
        return probe;
      case "invalid":
        throw new AutomationError("invalid_selector", probe.message ?? "Invalid selector");
      case "multiple":
        throw new AutomationError("selector_not_unique", probe.message ?? "Selector matched multiple elements");
      case "not-actionable":
        matched = true;
        lastMessage = probe.message ?? lastMessage;
        break;
    }
    await delay(POLL_INTERVAL_MS, signal);
  }

  if (matched) {
    throw new AutomationError("element_not_actionable", lastMessage);
  }
  throw new AutomationError("selector_timeout", `Selector timed out: ${selector}`);
}

async function waitForFillValue(
  context: PageContext,
  selector: string,
  expectedValue: string,
  deadline: number,
  signal: AbortSignal,
): Promise<void> {
  let lastMessage = "Element value did not match the requested fill value";
  while (Date.now() < deadline) {
    throwIfAborted(signal);
    try {
      const result = await evaluate<FillValueResult>(
        context,
        `(${readFillValue.toString()})(${JSON.stringify(selector)}, ${JSON.stringify(FILLABLE_INPUT_TYPES)})`,
      );
      if (result.status === "ready" && result.value === expectedValue) return;
      if (result.status === "invalid") {
        throw new AutomationError("invalid_selector", result.message ?? "Invalid selector");
      }
      if (result.status === "multiple") {
        throw new AutomationError(
          "selector_not_unique",
          result.message ?? "Selector matched multiple elements",
        );
      }
      if (result.message) lastMessage = result.message;
    } catch (error) {
      if (isAbortError(error) || error instanceof AutomationError) throw error;
    }
    await delay(POLL_INTERVAL_MS, signal);
  }
  throw new AutomationError("element_not_actionable", lastMessage);
}

async function evaluate<T>(context: PageContext, expression: string): Promise<T> {
  const response = await context.command<RuntimeEvaluateResult>("Runtime.evaluate", {
    expression,
    returnByValue: true,
    awaitPromise: true,
  });
  if (response.exceptionDetails) {
    throw new Error(
      response.exceptionDetails.exception?.description ??
        response.exceptionDetails.text ??
        "Page evaluation failed",
    );
  }
  return response.result?.value as T;
}

function probeElement(
  selector: string,
  mode: "click" | "fill" | "text",
  fillableInputTypes: string[],
): ProbeResult {
  let matches: Element[];
  try {
    matches = Array.from(document.querySelectorAll(selector));
  } catch (error) {
    return {
      status: "invalid",
      message: error instanceof Error ? error.message : "Invalid selector",
    };
  }
  if (matches.length === 0) return { status: "missing" };
  if (matches.length > 1) {
    return { status: "multiple", message: `Selector matched ${matches.length} elements` };
  }

  const element = matches[0];
  const style = getComputedStyle(element);
  const rect = element.getBoundingClientRect();
  if (
    !element.isConnected ||
    style.display === "none" ||
    style.visibility === "hidden" ||
    style.visibility === "collapse" ||
    style.opacity === "0" ||
    rect.width === 0 ||
    rect.height === 0
  ) {
    return { status: "not-actionable", message: "Element is not visible" };
  }

  if (mode === "text") {
    return {
      status: "ready",
      text: element instanceof HTMLElement ? element.innerText : element.textContent ?? "",
    };
  }

  if (element.matches(":disabled") || element.getAttribute("aria-disabled") === "true") {
    return { status: "not-actionable", message: "Element is disabled" };
  }

  if (mode === "fill") {
    const input = element instanceof HTMLInputElement;
    const textarea = element instanceof HTMLTextAreaElement;
    const editable = element instanceof HTMLElement && element.isContentEditable;
    if (!input && !textarea && !editable) {
      return { status: "not-actionable", message: "Element is not editable" };
    }
    if ((input || textarea) && element.readOnly) {
      return { status: "not-actionable", message: "Element is read-only" };
    }
    if (input && !fillableInputTypes.includes(element.type)) {
      return { status: "not-actionable", message: "Input type cannot be filled" };
    }

    (element as HTMLElement).focus();
    if (input || textarea) {
      element.select();
    } else {
      const range = document.createRange();
      range.selectNodeContents(element);
      const selection = getSelection();
      selection?.removeAllRanges();
      selection?.addRange(range);
    }
    return { status: "ready" };
  }

  element.scrollIntoView({ behavior: "instant", block: "center", inline: "center" });
  const clickRect = element.getBoundingClientRect();
  const x = clickRect.left + clickRect.width / 2;
  const y = clickRect.top + clickRect.height / 2;
  const hit = document.elementFromPoint(x, y);
  if (hit !== element && !element.contains(hit)) {
    return { status: "not-actionable", message: "Element is obscured" };
  }
  return { status: "ready", x, y };
}

function readFillValue(
  selector: string,
  fillableInputTypes: string[],
): FillValueResult {
  let matches: Element[];
  try {
    matches = Array.from(document.querySelectorAll(selector));
  } catch (error) {
    return {
      status: "invalid",
      message: error instanceof Error ? error.message : "Invalid selector",
    };
  }
  if (matches.length === 0) return { status: "missing" };
  if (matches.length > 1) {
    return { status: "multiple", message: `Selector matched ${matches.length} elements` };
  }

  const element = matches[0];
  if (element instanceof HTMLInputElement) {
    if (!fillableInputTypes.includes(element.type)) {
      return { status: "not-editable", message: "Input type cannot be filled" };
    }
    return { status: "ready", value: element.value };
  }
  if (element instanceof HTMLTextAreaElement) {
    return { status: "ready", value: element.value };
  }
  if (element instanceof HTMLElement && element.isContentEditable) {
    return { status: "ready", value: element.textContent ?? "" };
  }
  return { status: "not-editable", message: "Element is no longer editable" };
}

function extractElements(
  selector: string,
  fields: ExtractField[],
  maxItems: number,
  maxLength: number,
): ExtractProbeResult {
  let matches: Element[];
  try {
    matches = Array.from(document.querySelectorAll(selector));
    for (const field of fields) document.querySelector(field.selector);
  } catch (error) {
    return {
      status: "invalid",
      message: error instanceof Error ? error.message : "Invalid selector",
    };
  }
  if (matches.length === 0) return { status: "missing" };
  if (matches.length > maxItems) {
    return {
      status: "too-large",
      message: `Selector matched more than ${maxItems} elements`,
    };
  }

  const items = matches.map((item) => {
    const values: Record<string, string> = Object.create(null);
    for (const field of fields) {
      const element = item.querySelector(field.selector);
      if (!element) continue;
      const value = field.attribute
        ? element.getAttribute(field.attribute)
        : element instanceof HTMLElement
          ? element.innerText
          : element.textContent;
      if (value !== null) values[field.name] = value;
    }
    return values;
  });
  if (JSON.stringify(items).length > maxLength) {
    return {
      status: "too-large",
      message: `Extracted result exceeds ${maxLength} characters`,
    };
  }
  return { status: "ready", extract: { items } };
}

function parseExtractField(value: unknown): ExtractField {
  if (!isRecord(value) || typeof value.name !== "string" || value.name.length < 1 || value.name.length > 128) {
    throw new AutomationError(
      "invalid_argument",
      "extract field name must contain between 1 and 128 characters",
    );
  }
  const attribute = value.attribute;
  if (
    attribute !== undefined &&
    (typeof attribute !== "string" ||
      attribute.length < 1 ||
      attribute.length > 128 ||
      !/^[A-Za-z_][A-Za-z0-9_.:-]*$/.test(attribute))
  ) {
    throw new AutomationError("invalid_argument", "extract field attribute is invalid");
  }
  return {
    name: value.name,
    selector: readSelector(value.selector),
    attribute,
  };
}

function readTimeout(value: unknown, fallback: number, maximum: number): number {
  if (value === undefined) return fallback;
  if (!Number.isInteger(value) || Number(value) < 1 || Number(value) > maximum) {
    throw new AutomationError("invalid_argument", `timeoutMs must be between 1 and ${maximum}`);
  }
  return Number(value);
}

function readSelector(value: unknown): string {
  if (typeof value !== "string" || value.length < 1 || value.length > MAX_SELECTOR_LENGTH) {
    throw new AutomationError(
      "invalid_argument",
      `selector must contain between 1 and ${MAX_SELECTOR_LENGTH} characters`,
    );
  }
  return value;
}

function isHTTPURL(value: string): boolean {
  try {
    const url = new URL(value);
    return url.protocol === "http:" || url.protocol === "https:";
  } catch {
    return false;
  }
}
