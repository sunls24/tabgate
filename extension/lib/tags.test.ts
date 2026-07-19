/// <reference types="bun" />

import { describe, expect, test } from "bun:test";
import {
  normalizeAgentTags,
  normalizeTagKey,
  sameTags,
} from "./tags";

describe("agent tags", () => {
  test("normalizes and deduplicates tags", () => {
    expect(normalizeAgentTags([" Profile.XHS ", "login.xhs", "profile.xhs"])).toEqual([
      "login.xhs",
      "profile.xhs",
    ]);
  });

  test("rejects invalid keys", () => {
    expect(normalizeTagKey("profile xhs")).toBeUndefined();
    expect(normalizeTagKey("profile.xhs")).toBe("profile.xhs");
  });

  test("compares normalized tag snapshots", () => {
    expect(sameTags(["login.xhs", "profile.xhs"], ["login.xhs", "profile.xhs"])).toBe(true);
    expect(sameTags(["login.xhs"], ["profile.xhs"])).toBe(false);
  });
});
