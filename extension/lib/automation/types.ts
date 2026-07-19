export const MAX_EXECUTION_STEPS = 32;
export const MAX_EXECUTION_TIMEOUT_MS = 300_000;
export const MAX_STEP_TIMEOUT_MS = 60_000;
export const MAX_SELECTOR_LENGTH = 4_096;
export const MAX_VALUE_LENGTH = 256 * 1_024;
export const MAX_TEXT_LENGTH = 64 * 1_024;
export const MAX_EXTRACT_FIELDS = 16;
export const MAX_EXTRACT_ITEMS = 100;

export class AutomationError extends Error {
  constructor(
    readonly code: string,
    message: string,
  ) {
    super(message);
    this.name = "AutomationError";
  }
}

export type TabInfo = {
  id: number;
  windowId: number;
  index: number;
  url: string;
  title: string;
  active: boolean;
  pinned: boolean;
  status: string;
  controllable: boolean;
};

export type ActionStep = {
  id?: string;
  action: "navigate" | "click" | "fill" | "text" | "extract";
  url?: string;
  selector?: string;
  value?: string;
  fields?: ExtractField[];
  timeoutMs: number;
};

export type ExtractField = {
  name: string;
  selector: string;
  attribute?: string;
};

export type ExtractResult = {
  items: Record<string, string>[];
};

export type ActionResult = {
  id?: string;
  tab?: TabInfo;
  text?: string;
  extract?: ExtractResult;
};

export type ActionFailure = {
  stepIndex: number;
  stepId?: string;
  action: ActionStep["action"];
  error: { code: string; message: string };
};

export type ExecuteActionsResult = {
  results: ActionResult[];
  failure?: ActionFailure;
};

export function isRecord(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === "object" && !Array.isArray(value);
}

export function asAutomationError(error: unknown): AutomationError {
  if (error instanceof AutomationError) return error;
  return new AutomationError(
    "agent_command_failed",
    error instanceof Error ? error.message : "Automation action failed",
  );
}

export function throwIfAborted(signal: AbortSignal): void {
  if (signal.aborted) throw new DOMException("Request canceled", "AbortError");
}

export function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === "AbortError";
}

export function delay(ms: number, signal: AbortSignal): Promise<void> {
  throwIfAborted(signal);
  return new Promise((resolve, reject) => {
    const timer = setTimeout(finish, ms);
    signal.addEventListener("abort", cancel, { once: true });

    function finish(): void {
      signal.removeEventListener("abort", cancel);
      resolve();
    }

    function cancel(): void {
      clearTimeout(timer);
      reject(new DOMException("Request canceled", "AbortError"));
    }
  });
}
