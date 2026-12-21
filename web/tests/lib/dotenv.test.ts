import { isEnvKey, parseDotenv } from "@/lib/dotenv";

describe("parseDotenv", () => {
  it("reads pairs, skipping blanks and comments", () => {
    expect(parseDotenv("# a comment\n\nA=1\nB = two\n")).toEqual([{ key: "A", value: "1" }, { key: "B", value: "two" }]);
  });
  it("handles export, quotes, escapes and trailing comments", () => {
    expect(parseDotenv('export A="x y"\nB=\'q\'\nC="line1\\nline2"\nD=plain # note\nE="keeps # inside"')).toEqual([
      { key: "A", value: "x y" }, { key: "B", value: "q" }, { key: "C", value: "line1\nline2" }, { key: "D", value: "plain" }, { key: "E", value: "keeps # inside" },
    ]);
  });
  it("keeps '=' inside values, ignores invalid names, and a later duplicate wins", () => {
    expect(parseDotenv("URL=postgres://u:p@h/db?x=1\n1BAD=no\nnoequals\nA=1\nA=2")).toEqual([{ key: "URL", value: "postgres://u:p@h/db?x=1" }, { key: "A", value: "2" }]);
  });
  it("accepts CRLF and returns nothing for plain text", () => {
    expect(parseDotenv("A=1\r\nB=2\r\n")).toHaveLength(2);
    expect(parseDotenv("just some words")).toEqual([]);
  });
  it("validates names", () => {
    expect(["A", "_x", "A1_b"].every(isEnvKey)).toBe(true);
    expect(["1A", "a-b", "", "a b"].some(isEnvKey)).toBe(false);
  });
});
