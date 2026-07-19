export const AGENT_TAGS_KEY = "agentTags";
export const MAX_AGENT_TAGS = 32;

const TAG_PATTERN = /^[a-z0-9][a-z0-9._/-]{0,63}$/;

export function normalizeTagKey(value: string): string | undefined {
  const key = value.trim().toLowerCase();
  return TAG_PATTERN.test(key) ? key : undefined;
}

export function normalizeAgentTags(value: unknown): string[] {
  return normalizeTagList(value).slice(0, MAX_AGENT_TAGS);
}

export function sameTags(left: string[], right: string[]): boolean {
  return (
    left.length === right.length &&
    left.every((value, index) => value === right[index])
  );
}

function normalizeTagList(value: unknown): string[] {
  if (!Array.isArray(value)) return [];

  const tags = new Set<string>();
  for (const item of value) {
    if (typeof item !== "string") continue;
    const tag = normalizeTagKey(item);
    if (tag) tags.add(tag);
  }
  return [...tags].sort();
}
