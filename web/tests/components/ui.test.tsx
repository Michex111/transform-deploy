import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { LogViewer } from "@/components/app/log-viewer";
import { StatusDot } from "@/components/app/status-dot";
import { ThemeToggle } from "@/components/app/theme-toggle";

const lines = [
  { time: "15:00:00.000", text: "starting" },
  { time: "15:00:01.000", text: "WARNING: slow disk", level: "warn" as const },
  { time: "15:00:02.000", text: "done" },
];

describe("StatusDot", () => {
  it("shows the word, not just a color", () => {
    render(<StatusDot status="error" />);
    expect(screen.getByText("Error")).toBeInTheDocument();
  });
});

describe("LogViewer", () => {
  it("counts lines and warnings and tints the warning row", () => {
    render(<LogViewer lines={lines} />);
    expect(screen.getByText("3 lines")).toBeInTheDocument();
    expect(screen.getByText("WARNING: slow disk").parentElement?.className).toContain("bg-amber");
  });
  it("filters with Find in logs", async () => {
    render(<LogViewer lines={lines} />);
    await userEvent.type(screen.getByLabelText("Find in logs"), "slow");
    expect(screen.queryByText("starting")).not.toBeInTheDocument();
    expect(screen.getByText("WARNING: slow disk")).toBeInTheDocument();
  });
});

describe("ThemeToggle", () => {
  it("switches the html class and remembers the choice", async () => {
    document.documentElement.className = "dark";
    render(<ThemeToggle />);
    await userEvent.click(screen.getByRole("button", { name: /light theme/i }));
    expect(document.documentElement).toHaveClass("light");
    expect(localStorage.getItem("theme")).toBe("light");
  });
});
