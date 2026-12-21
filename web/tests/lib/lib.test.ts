import { levelOf } from "@/components/app/log-viewer";
import { bytes, duration, number, shortSha, when } from "@/lib/format";
import { avg, chartRows, last } from "@/lib/metrics";
import { deploymentStatus } from "@/lib/status";
import { parseNdjson } from "@/lib/stream";

describe("format", () => {
  it("formats durations", () => {
    expect(duration(9_000)).toBe("9s");
    expect(duration(72_000)).toBe("1m 12s");
    expect(duration(3_780_000)).toBe("1h 3m");
  });
  it("formats relative times under a day and dates after", () => {
    const now = new Date("2026-05-20T12:00:00Z");
    expect(when("2026-05-20T11:48:00Z", now)).toBe("12m ago");
    expect(when("2026-05-20T09:00:00Z", now)).toBe("3h ago");
    expect(when("2026-05-15T09:00:00Z", now)).toBe("May 15");
    expect(when("2025-05-15T09:00:00Z", now)).toBe("May 15, 2025");
  });
  it("formats bytes and metric units", () => {
    expect(bytes(512)).toBe("512B");
    expect(bytes(84_000_000)).toBe("84MB");
    expect(number(0.018, "seconds")).toBe("18ms");
    expect(number(12.34, "percent")).toBe("12%");
    expect(number(1500)).toBe("1.5K");
  });
  it("shortens a sha to 7 characters", () => expect(shortSha("86ea0e9c1f")).toBe("86ea0e9"));
});

describe("levelOf", () => {
  it("tints warnings and errors, not ordinary lines", () => {
    expect(levelOf("WARNING: lockfile is older")).toBe("warn");
    expect(levelOf("src/a.ts(1,2): error TS2322: nope")).toBe("error");
    expect(levelOf('ERROR: process "/bin/sh -c x" did not complete successfully: exit code 2')).toBe("error");
    expect(levelOf("Step 4/8 : RUN pnpm install")).toBe("info");
    expect(levelOf("Pushed: sha256:abc (84 MB)")).toBe("info");
  });
});

describe("deploymentStatus", () => {
  it("uses the dashboard's words", () => {
    expect(deploymentStatus({ status: "succeeded" }).label).toBe("Ready");
    expect(deploymentStatus({ status: "failed" })).toEqual({ status: "error", label: "Error" });
    expect(deploymentStatus({ status: "superseded" }).label).toBe("Superseded");
  });
});

describe("metrics helpers", () => {
  const s = { name: "cpu" as const, unit: "percent", points: [[1, 10], [2, null], [3, 30]] };
  it("merges series by time and skips nulls", () => {
    expect(chartRows([s], ["cpu"])).toEqual([{ t: 1, cpu: 10 }, { t: 3, cpu: 30 }]);
  });
  it("reads the last and average value", () => {
    expect(last(s)).toBe(30);
    expect(avg(s)).toBe(20);
    expect(last(undefined)).toBeUndefined();
  });
});

describe("parseNdjson", () => {
  it("skips blank and half-written lines", () => {
    expect(parseNdjson<{ a: number }>('{"a":1}\n\n{"a":2}\n{"a"')).toEqual([{ a: 1 }, { a: 2 }]);
  });
});
