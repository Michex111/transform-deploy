import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterSignIn, localPath } from "@/features/auth/return-to";
import { open } from "./open";

beforeEach(() => {
  localStorage.removeItem("mock_session");
});
afterEach(() => vi.restoreAllMocks());

const signedIn = () => localStorage.getItem("mock_session") === "1";

async function logIn(user: ReturnType<typeof userEvent.setup>, name = "ada", password = "correct-horse") {
  await user.type(await screen.findByLabelText("Email or username"), name);
  await user.type(screen.getByLabelText("Password"), password);
  await user.click(screen.getByRole("button", { name: "Log In" }));
}

describe("return_to", () => {
  it("follows only paths on this site", () => {
    expect(localPath("/acme?tab=1")).toBe("/acme?tab=1");
    for (const bad of [undefined, "", "https://evil.example", "//evil.example", "/\\evil.example", "/\t/evil.example", "javascript:alert(1)"]) expect(localPath(bad)).toBe("/");
  });

  it("loads a control plane page in full rather than routing to it", async () => {
    const load = vi.spyOn(afterSignIn, "load").mockImplementation(() => {});
    open("/login?return_to=%2Fauth%2Fgithub%2Fcomplete%3Fx%3D1");
    await logIn(userEvent.setup());
    await waitFor(() => expect(load).toHaveBeenCalledWith("/auth/github/complete?x=1"));
  });
});

describe("log in", () => {
  it("says what is missing and focuses the first such field, sending nothing", async () => {
    const user = userEvent.setup();
    open("/login");
    await user.click(await screen.findByRole("button", { name: "Log In" }));
    expect(screen.getByText("Enter your email or username.")).toBeInTheDocument();
    expect(screen.getByText("Enter your password.")).toBeInTheDocument();
    expect(screen.getByLabelText("Email or username")).toHaveFocus();
    expect(screen.getByLabelText("Email or username")).toHaveAttribute("aria-invalid", "true");
    expect(signedIn()).toBe(false);
  });

  it("shows a refusal and stays", async () => {
    const router = open("/login");
    await logIn(userEvent.setup(), "ada", "wrong-password");
    expect(await screen.findByRole("alert")).toHaveTextContent("Incorrect email, username or password.");
    expect(router.state.location.pathname).toBe("/login");
  });

  it("offers the confirmation email again to an unconfirmed address", async () => {
    const user = userEvent.setup();
    open("/login");
    await logIn(user, "unverified@example.test");
    await user.click(await screen.findByRole("button", { name: "Resend email" }));
    expect(await screen.findByText(/Sent\./)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Resend in \d+s/ })).toBeDisabled();
  });

  it("can show the password", async () => {
    const user = userEvent.setup();
    open("/login");
    const field = await screen.findByLabelText("Password");
    expect(field).toHaveAttribute("type", "password");
    await user.click(screen.getByRole("button", { name: "Show password" }));
    expect(field).toHaveAttribute("type", "text");
  });
});

describe("sign up", () => {
  async function fill(user: ReturnType<typeof userEvent.setup>, v: { email: string; username: string; password: string }) {
    await user.type(await screen.findByLabelText("Email"), v.email);
    await user.type(screen.getByLabelText("Username"), v.username);
    await user.type(screen.getByLabelText("Password"), v.password);
    await user.click(screen.getByRole("button", { name: "Create Account" }));
  }

  it("checks the fields before sending", async () => {
    const user = userEvent.setup();
    open("/signup");
    await fill(user, { email: "ada", username: "ab", password: "short" });
    expect(screen.getByText("Enter your email address.")).toBeInTheDocument();
    expect(screen.getByText("Use at least 3 characters.")).toBeInTheDocument();
    expect(screen.getByText("Use at least 8 characters.")).toBeInTheDocument();
    expect(screen.getByLabelText("Email")).toHaveFocus();
  });

  it("signs a new account straight in when there is nothing to confirm", async () => {
    const router = open("/signup?return_to=%2Facme");
    await fill(userEvent.setup(), { email: "new@example.test", username: "newbie", password: "correct-horse" });
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme"));
    expect(signedIn()).toBe(true);
  });

  it("asks to check the inbox, with a wait before resending", async () => {
    open("/signup");
    await fill(userEvent.setup(), { email: "unverified@example.test", username: "newbie", password: "correct-horse" });
    expect(await screen.findByRole("heading", { name: "Check your email" })).toBeInTheDocument();
    expect(screen.getByText("unverified@example.test")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Resend in \d+s/ })).toBeDisabled();
    expect(signedIn()).toBe(false);
  });

  it("says when the name is taken", async () => {
    open("/signup");
    await fill(userEvent.setup(), { email: "new@example.test", username: "taken", password: "correct-horse" });
    expect(await screen.findByRole("alert")).toHaveTextContent("already in use");
  });
});

describe("email links", () => {
  it("confirms on a press, and takes the token out of the address", async () => {
    const router = open("/verify-email?token=abc");
    const button = await screen.findByRole("button", { name: "Confirm Email" });
    await waitFor(() => expect(router.history.location.href).toBe("/verify-email"));
    await userEvent.click(button);
    expect(await screen.findByRole("heading", { name: "Email confirmed" })).toBeInTheDocument();
    expect(screen.getByText("You can now log in as ada.")).toBeInTheDocument();
  });

  it("offers a new confirmation link when the old one is dead", async () => {
    const user = userEvent.setup();
    open("/verify-email?token=expired");
    await user.click(await screen.findByRole("button", { name: "Confirm Email" }));
    expect(await screen.findByRole("heading", { name: "This link no longer works" })).toBeInTheDocument();
    await user.type(screen.getByLabelText("Email"), "ada@example.test");
    await user.click(screen.getByRole("button", { name: "Send New Link" }));
    expect(await screen.findByRole("heading", { name: "Check your email" })).toBeInTheDocument();
  });

  it("answers a reset request without saying whether the account exists", async () => {
    const user = userEvent.setup();
    open("/login");
    await user.click(await screen.findByRole("link", { name: "Forgot password?" }));
    await user.type(await screen.findByLabelText("Email"), "nobody@example.test");
    await user.click(screen.getByRole("button", { name: "Send Reset Link" }));
    expect(await screen.findByText(/If there is an account for nobody@example.test/)).toBeInTheDocument();
  });

  it("sets a new password", async () => {
    const user = userEvent.setup();
    const router = open("/reset-password?token=abc");
    await user.type(await screen.findByLabelText("New password"), "a-new-passphrase");
    expect(router.history.location.href).toBe("/reset-password");
    await user.click(screen.getByRole("button", { name: "Change Password" }));
    expect(await screen.findByRole("heading", { name: "Password changed" })).toBeInTheDocument();
  });

  it("sends a dead or missing reset link to ask for another", async () => {
    open("/reset-password");
    expect(await screen.findByRole("link", { name: "Send a new link" })).toHaveAttribute("href", "/forgot-password");
  });
});
