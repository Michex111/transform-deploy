import { describe, expect, it } from "vitest";
import { formatBytes, shortSha, timeAgo } from "../../src/lib/format";
import { parseTimelineEvent, streamUrl } from "../../src/lib/eventStream";

describe("timeAgo", () => {
  const now = Date.parse("2026-12-17T12:00:00Z");
  const ago = (s: number) => new Date(now - s * 1000).toISOString();
  it("speaks in the largest sensible unit", () => {
    expect(timeAgo(ago(1), now)).toBe("just now");
    expect(timeAgo(ago(30), now)).toBe("30s ago");
    expect(timeAgo(ago(120), now)).toBe("2m ago");
    expect(timeAgo(ago(3 * 3600), now)).toBe("3h ago");
    expect(timeAgo(ago(2 * 86400), now)).toBe("2d ago");
  });
  it("shows a date for old times and handles missing or broken input", () => {
    expect(timeAgo(ago(90 * 86400), now)).toBe("2026-09-18");
    expect(timeAgo(null, now)).toBe("never");
    expect(timeAgo(undefined, now)).toBe("never");
    expect(timeAgo("not a time", now)).toBe("unknown");
  });
});

describe("format helpers", () => {
  it("shortens commits", () => {
    expect(shortSha("0123456789abcdef")).toBe("0123456");
    expect(shortSha(null)).toBe("—");
  });
  it("formats sizes", () => {
    expect(formatBytes(512 << 20)).toBe("512 MiB");
    expect(formatBytes(2 * 2 ** 30)).toBe("2 GiB");
    expect(formatBytes(1.5 * 2 ** 30)).toBe("1.5 GiB");
    expect(formatBytes(undefined)).toBe("—");
  });
});

describe("the live timeline", () => {
  it("builds the stream address from the filter and where to continue", () => {
    expect(streamUrl("acme", { serviceEnv: "e1" }, 42)).toBe("/api/v1/orgs/acme/events?service_env=e1&after=42");
    expect(streamUrl("acme", { project: "p", kinds: ["deploy.failed", "deploy.started"] }, 0)).toBe(
      "/api/v1/orgs/acme/events?project=p&kind=deploy.failed&kind=deploy.started&after=0",
    );
  });
  it("asks for after=0, not for nothing, when the list is empty", () => {
    expect(streamUrl("acme", {}, 0)).toContain("after=0");
  });
  it("accepts an event and ignores everything else", () => {
    const e = parseTimelineEvent('{"id":7,"kind":"deploy.failed","actor_kind":"system","payload":{},"created_at":"2026-12-17T00:00:00Z"}');
    expect(e?.id).toBe(7);
    expect(parseTimelineEvent("not json")).toBeNull();
    expect(parseTimelineEvent("null")).toBeNull();
    expect(parseTimelineEvent('{"kind":"deploy.failed"}')).toBeNull();
    expect(parseTimelineEvent('{"id":"7","kind":"x"}')).toBeNull();
  });
});
