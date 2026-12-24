import { useQueryClient } from "@tanstack/react-query";
import { Link, useRouter, useSearch } from "@tanstack/react-router";
import { useRef, useState } from "react";
import { authApi } from "@/api/auth";
import { ApiError } from "@/api/client";
import { MOCK, MOCK_SESSION_KEY } from "@/api/mock-flag";
import { GitHubMark } from "@/components/app/logo";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { afterSignIn, isServerPath, localPath } from "./return-to";
import { ResendButton } from "./resend";
import { AuthShell, failureText, isEmail, linkClass, Notice, PasswordInput, SubmitButton, useAuthForm } from "./shell";

/** What the control plane's `?github_error=<code>` means for the person who just came back from GitHub. */
export const GITHUB_ERRORS: Record<string, string> = {
  access_denied: "GitHub sign-in was cancelled or the account is disabled.",
  not_authorized: "That GitHub account isn't allowed to do this.",
  github_taken: "That GitHub account is already linked to another Transform user.",
  github_conflict: "Your account is already linked to a different GitHub account.",
  installation_taken: "That GitHub installation belongs to another organization.",
  install_pending: "The GitHub App install is waiting for an organization owner to approve it.",
  failed: "GitHub sign-in didn't complete. Try again, or use your Transform ID below.",
};

/** Enter the app with the new session: whatever was cached belongs to the signed-out visitor. */
function useEnter() {
  const qc = useQueryClient();
  const router = useRouter();
  return (returnTo?: string) => {
    const to = localPath(returnTo);
    qc.clear();
    // Some ways back are pages the control plane serves (linking GitHub, a protected deployment).
    if (isServerPath(to)) afterSignIn.load(to);
    else router.history.push(to);
  };
}

function GitHubButton({ returnTo }: { returnTo?: string }) {
  const enter = useEnter();
  const go = () => {
    // In mock mode there is no GitHub: pretend the redirect came back signed in.
    if (MOCK) {
      localStorage.setItem(MOCK_SESSION_KEY, "1");
      return enter(returnTo);
    }
    afterSignIn.load(returnTo ? `/auth/github/login?return_to=${encodeURIComponent(returnTo)}` : "/auth/github/login");
  };
  return (
    <>
      <Button size="lg" className="mt-8 h-10 w-full" onClick={go}>
        <GitHubMark /> Continue with GitHub
      </Button>
      <div className="mt-4 flex items-center gap-3 text-xs text-faint">
        <span className="h-px flex-1 bg-line" /> or <span className="h-px flex-1 bg-line" />
      </div>
    </>
  );
}

export function LoginPage() {
  const { return_to, github_error } = useSearch({ strict: false }) as { return_to?: string; github_error?: string };
  const enter = useEnter();
  const [name, setName] = useState("");
  const form = useAuthForm(
    (v) => ({ login: v.login ? undefined : "Enter your email or username.", password: v.password ? undefined : "Enter your password." }),
    async (v) => {
      setName(v.login!);
      await authApi.login(v.login!, v.password!);
      enter(return_to);
    },
  );
  const unverified = form.failure instanceof ApiError && form.failure.code === "email_not_verified";

  return (
    <AuthShell
      title="Log in to Transform"
      tab="Log in"
      lead="Welcome back."
      footer={<>New to Transform? <Link to="/signup" search={{ return_to }} className={linkClass}>Sign up</Link></>}
    >
      {github_error && <Notice>{GITHUB_ERRORS[github_error] ?? GITHUB_ERRORS.failed}</Notice>}
      <GitHubButton returnTo={return_to} />
      <form {...form.props} className="mt-4 space-y-4">
        <Field label="Email or username" error={form.errors.login}>
          <Input name="login" autoComplete="username" autoCapitalize="none" spellCheck={false} maxLength={255} wrapperClassName="h-10" />
        </Field>
        <Field label="Password" error={form.errors.password}>
          <PasswordInput name="password" autoComplete="current-password" maxLength={128} />
        </Field>
        <p className="text-right"><Link to="/forgot-password" className={linkClass}>Forgot password?</Link></p>
        {form.failure && <Notice>{failureText(form.failure)}</Notice>}
        <SubmitButton busy={form.busy} busyLabel="Logging in…">Log In</SubmitButton>
      </form>
      {unverified && (isEmail(name)
        ? <ResendButton email={name} />
        : <p className="mt-4 text-center"><Link to="/verify-email" className={linkClass}>Send the link again</Link></p>)}
    </AuthShell>
  );
}

export function SignupPage() {
  const { return_to } = useSearch({ strict: false }) as { return_to?: string };
  const enter = useEnter();
  const router = useRouter();
  const [pending, setPending] = useState<string>();
  const created = useRef(false);
  const form = useAuthForm(
    (v) => ({
      email: isEmail(v.email!) ? undefined : "Enter your email address.",
      username: v.username!.length >= 3 ? undefined : "Use at least 3 characters.",
      password: v.password!.length >= 8 ? undefined : "Use at least 8 characters.",
    }),
    async (v) => {
      const { email_verified } = await authApi.register({
        username: v.username!, email: v.email!, password: v.password!,
        ...(v.first_name && { first_name: v.first_name }), ...(v.last_name && { last_name: v.last_name }),
      });
      created.current = true;
      if (!email_verified) return setPending(v.email);
      try {
        await authApi.login(v.username!, v.password!);
      } catch {
        // The account exists; signing in is what failed. Let them do that themselves.
        return router.history.push("/login");
      }
      enter(return_to);
    },
  );

  if (pending) {
    return (
      <AuthShell
        title="Check your email"
        lead={<>We sent a confirmation link to <span className="font-medium text-fg">{pending}</span>. Open it to finish signing up.</>}
        footer={<Link to="/login" search={{ return_to }} className={linkClass}>Back to log in</Link>}
      >
        <ResendButton email={pending} justSent />
      </AuthShell>
    );
  }

  return (
    <AuthShell
      title="Create your Transform account"
      tab="Sign up"
      lead="Deploy from a GitHub repo in minutes."
      footer={<>Already have an account? <Link to="/login" search={{ return_to }} className={linkClass}>Log in</Link></>}
    >
      <GitHubButton returnTo={return_to} />
      <form {...form.props} className="mt-4 space-y-4">
        <div className="grid grid-cols-2 gap-3">
          <Field label="First name" error={form.errors.first_name}>
            <Input name="first_name" autoComplete="given-name" maxLength={50} wrapperClassName="h-10" />
          </Field>
          <Field label="Last name" error={form.errors.last_name}>
            <Input name="last_name" autoComplete="family-name" maxLength={50} wrapperClassName="h-10" />
          </Field>
        </div>
        <Field label="Email" error={form.errors.email}>
          <Input name="email" type="email" autoComplete="email" maxLength={255} wrapperClassName="h-10" />
        </Field>
        <Field label="Username" error={form.errors.username}>
          <Input name="username" autoComplete="username" autoCapitalize="none" spellCheck={false} maxLength={50} wrapperClassName="h-10" />
        </Field>
        <Field label="Password" error={form.errors.password} hint="At least 8 characters.">
          <PasswordInput name="password" autoComplete="new-password" maxLength={128} />
        </Field>
        {form.failure && <Notice>{failureText(form.failure)}</Notice>}
        <SubmitButton busy={form.busy} busyLabel="Creating account…">Create Account</SubmitButton>
      </form>
    </AuthShell>
  );
}
