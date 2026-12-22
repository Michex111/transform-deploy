import { docsMarkdown } from "../docs-markdown";

it("builds each docs page as Markdown with its title in place of the front matter", () => {
  const files: Record<string, string> = {};
  const plugin = docsMarkdown(`${process.cwd()}/docs`);
  (plugin.generateBundle as unknown as () => void).call({ emitFile: (f: { fileName: string; source: string }) => (files[f.fileName] = f.source) });
  expect(files["docs/getting-started.md"]).toMatch(/^# /);
  expect(files["docs/getting-started.md"]).not.toMatch(/^---/);
  expect(Object.keys(files).some((f) => /2026-/.test(f))).toBe(false);
});
