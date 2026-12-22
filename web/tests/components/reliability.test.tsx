import { fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { DataTable } from "@/components/ui/data-table";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { toast } from "@/components/ui/toaster";
import { copyToast } from "@/lib/copy";

const rows = [{ n: 3 }, { n: 1 }, { n: 4 }, { n: 2 }];
const columns = [{ id: "n", header: "N", sort: (r: { n: number }) => r.n, cell: (r: { n: number }) => r.n }];
const cells = () => screen.getAllByRole("cell").map((c) => c.textContent);

describe("tables", () => {
  it("sorts every row before cutting the page", async () => {
    render(<DataTable columns={columns} rows={rows} getKey={(r) => String(r.n)} page={{ index: 0, size: 2 }} />);
    expect(cells()).toEqual(["3", "1"]);
    await userEvent.click(screen.getByRole("button", { name: "N" }));
    expect(cells()).toEqual(["1", "2"]);
  });

  it("opens a clickable row from the keyboard", () => {
    const open = vi.fn();
    render(<DataTable columns={columns} rows={rows} getKey={(r) => String(r.n)} onRowClick={open} />);
    const row = screen.getAllByRole("row")[1]!;
    expect(row).toHaveAttribute("tabindex", "0");
    fireEvent.keyDown(row, { key: "Enter" });
    fireEvent.keyDown(row, { key: " " });
    expect(open).toHaveBeenCalledTimes(2);
    expect(open).toHaveBeenCalledWith({ n: 3 });
  });
});

describe("keyboard and labels", () => {
  function Pick() {
    const [v, set] = useState("a");
    return <Segmented label="Pick" value={v} onChange={set} options={[{ value: "a", label: "A" }, { value: "b", label: "B" }]} />;
  }
  it("moves a radio group with the arrow keys", async () => {
    render(<Pick />);
    const group = screen.getByRole("radiogroup", { name: "Pick" });
    within(group).getByRole("radio", { name: "A" }).focus();
    await userEvent.keyboard("{ArrowRight}");
    expect(within(group).getByRole("radio", { name: "B" })).toHaveAttribute("aria-checked", "true");
    expect(within(group).getByRole("radio", { name: "B" })).toHaveFocus();
    await userEvent.keyboard("{ArrowRight}");
    expect(within(group).getByRole("radio", { name: "A" })).toHaveAttribute("aria-checked", "true");
  });

  it("ties a field's label and hint to its input", () => {
    render(<Field label="Branch" hint="Pushes here deploy."><Input /></Field>);
    const input = screen.getByLabelText("Branch");
    expect(input).toHaveAccessibleDescription("Pushes here deploy.");
  });
});

describe("copying", () => {
  const set = (writeText?: (t: string) => Promise<void>) => Object.defineProperty(navigator, "clipboard", { configurable: true, value: writeText ? { writeText } : undefined });
  afterEach(() => vi.restoreAllMocks());

  it("confirms only when the copy worked", async () => {
    const ok = vi.spyOn(toast, "success");
    const bad = vi.spyOn(toast, "error");
    set(() => Promise.resolve());
    expect(await copyToast("x", "Copied it")).toBe(true);
    expect(ok).toHaveBeenCalledWith("Copied it");
    ok.mockClear();
    set(() => Promise.reject(new Error("denied")));
    expect(await copyToast("x")).toBe(false);
    set(undefined);
    expect(await copyToast("x")).toBe(false);
    expect(ok).not.toHaveBeenCalled();
    expect(bad).toHaveBeenCalledTimes(2);
  });
});
