import { describe, expect, it } from "vitest";
import type { TimelineEvent } from "../../src/api/types";
import { describeEvent, mergeEvent } from "../../src/features/events";

const ev = (id: number, kind: string, payload: Record<string, unknown> = {}): TimelineEvent =>
  ({ id, kind, actor_kind: "system", payload, created_at: "2026-12-17T00:00:00Z" }) as TimelineEvent;

describe("describeEvent", () => {
  it("puts a failure's reason in the sentence", () => {
    expect(describeEvent(ev(1, "deploy.failed", { message: "health check failed" }))).toBe("Deployment failed: health check failed");
    expect(describeEvent(ev(2, "deploy.failed"))).toBe("Deployment failed");
  });
  it("describes plan changes", () => {
    expect(describeEvent(ev(3, "org.plan_changed", { from: "free", to: "pro" }))).toBe("Plan changed from free to pro");
  });
  it("shows a kind it does not know as it is, because the server's list grows", () => {
    expect(describeEvent(ev(4, "disk.resized"))).toBe("disk.resized");
  });
  it("tolerates a payload without the expected fields", () => {
    expect(describeEvent(ev(5, "org.plan_changed"))).toBe("Plan changed from ? to ?");
    expect(describeEvent({ ...ev(6, "deploy.started"), payload: undefined as never })).toBe("Deployment started");
  });
});

describe("mergeEvent", () => {
  it("adds a live event at the top", () => {
    expect(mergeEvent([ev(2, "a.b"), ev(1, "a.b")], ev(3, "a.b")).map((e) => e.id)).toEqual([3, 2, 1]);
  });
  it("ignores an event already in the list (the stream and the list overlap by one)", () => {
    const list = [ev(2, "a.b"), ev(1, "a.b")];
    expect(mergeEvent(list, ev(2, "a.b"))).toBe(list);
  });
  it("keeps the order if events arrive late", () => {
    expect(mergeEvent([ev(5, "a.b"), ev(1, "a.b")], ev(3, "a.b")).map((e) => e.id)).toEqual([5, 3, 1]);
  });
  it("bounds the list", () => {
    const big = Array.from({ length: 200 }, (_, i) => ev(1000 - i, "a.b"));
    const out = mergeEvent(big, ev(2000, "a.b"));
    expect(out).toHaveLength(200);
    expect(out[0]!.id).toBe(2000);
  });
});
