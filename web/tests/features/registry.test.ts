import { describe, expect, it } from "vitest";
import { features } from "../../src/features";
import { buildNav, validateFeatures, type Feature } from "../../src/features/registry";

const f = (id: string, section: Feature["section"], path = id): Feature => ({ id, section, label: id, path, component: () => null });

describe("navigation from the registry", () => {
  it("groups by section in the fixed order and leaves out empty sections", () => {
    const nav = buildNav([f("logs", "monitor"), f("settings", "core"), f("events", "monitor"), f("deploy", "actions")]);
    expect(nav.map((s) => s.label)).toEqual(["Core", "Monitor", "Direct actions"]);
    expect(nav[1]!.items.map((i) => i.id)).toEqual(["logs", "events"]);
  });
  it("is empty for an empty registry", () => {
    expect(buildNav([])).toEqual([]);
  });
});

describe("registry validation", () => {
  it("refuses duplicate ids and paths and bad path segments", () => {
    expect(() => validateFeatures([f("a", "core"), f("a", "core", "b")])).toThrow(/registered twice/);
    expect(() => validateFeatures([f("a", "core", "x"), f("b", "core", "x")])).toThrow(/registered twice/);
    expect(() => validateFeatures([f("a", "core", "Has Space")])).toThrow(/lower-case segment/);
    expect(() => validateFeatures([f("a", "core", "a/b")])).toThrow(/lower-case segment/);
  });
  it("accepts the real registry", () => {
    expect(() => validateFeatures(features)).not.toThrow();
    expect(features.length).toBeGreaterThan(0);
  });
});
