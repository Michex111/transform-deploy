import { Link, useRouter, useSearch } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { authApi } from "@/api/auth";
import { ApiError } from "@/api/client";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { ResendButton } from "./resend";
import { AuthShell, failureText, isEmail, linkClass, Notice, PasswordInput, SubmitButton, useAuthForm } from "./shell";

const toLogin = <Link to="/login" className={linkClass}>Back to log in</Link>;
const badLink = (e: ApiError | string | undefined) => e instanceof ApiError && e.code === "bad_link";

/** The token of an emailed link, kept in memory and taken out of the address bar (and so out of history). */
function useEmailToken(): string | undefined {
  const { token } = useSearch({ strict: false }) as { token?: string };
  const router = useRouter();
  const [kept] = useState(token);
  useEffect(() => {
    if (token) router.history.replace(router.history.location.pathname);
  }, [token, router]);
  return kept;
}

/** Ask for an email address and send one of the two emails to it. */
function AskForEmail({ title, lead, submit, send, sentTitle, sentLead }: {
  title: string; lead: string; submit: string; send: (email: string) => Promise<unknown>; sentTitle: string; sentLead: (email: string) => string;
}) {
  const [sent, setSent] = useState<string>();
  const form = useAuthForm(
    (v) => ({ email: isEmail(v.email!) ? undefined : "Enter your email address." }),
    async (v) => {
      await send(v.email!);
      setSent(v.email);
    },
  );
  if (sent) {
    return (
      <AuthShell title={sentTitle} lead={sentLead(sent)} footer={toLogin}>
        <ResendButton email={sent} send={send} justSent />
      </AuthShell>
    );
  }
  return (
    <AuthShell title={title} lead={lead} footer={toLogin}>
      <form {...form.props}>
        <Field label="Email" error={form.errors.email}>
          <Input name="email" type="email" autoComplete="email" maxLength={255} wrapperClassName="h-10" />
        </Field>
        {form.failure && <Notice>{failureText(form.failure)}</Notice>}
        <SubmitButton busy={form.busy} busyLabel="Sending…">{submit}</SubmitButton>
      </form>
    </AuthShell>
  );
}

export function ForgotPasswordPage() {
  return (
    <AskForEmail
      title="Reset your password"
      lead="Enter the email address of your account."
      submit="Send Reset Link"
      send={authApi.forgotPassword}
      sentTitle="Check your email"
      sentLead={(email) => `If there is an account for ${email}, a link to reset its password is on the way.`}
    />
  );
}

export function VerifyEmailPage() {
  const token = useEmailToken();
  const [done, setDone] = useState<string>();
  // A button rather than confirming on arrival: mail scanners open links, and a link works once.
  const form = useAuthForm(() => ({}), async () => setDone((await authApi.verifyEmail(token!)).username));

  if (done !== undefined) {
    return (
      <AuthShell title="Email confirmed" lead={done ? `You can now log in as ${done}.` : "You can now log in."}>
        <p className="mt-8 text-center"><Link to="/login" className={linkClass}>Log in</Link></p>
      </AuthShell>
    );
  }
  if (!token || badLink(form.failure)) {
    return (
      <AskForEmail
        title={token ? "This link no longer works" : "Confirm your email"}
        lead={token ? "Confirmation links work once and expire. Send yourself a new one." : "We'll send you a new confirmation link."}
        submit="Send New Link"
        send={authApi.resendVerification}
        sentTitle="Check your email"
        sentLead={(email) => `If ${email} is waiting to be confirmed, a new link is on the way.`}
      />
    );
  }
  return (
    <AuthShell title="Confirm your email" lead="One press finishes setting up your account." footer={toLogin}>
      <form {...form.props}>
        {form.failure && <Notice>{failureText(form.failure)}</Notice>}
        <SubmitButton busy={form.busy} busyLabel="Confirming…">Confirm Email</SubmitButton>
      </form>
    </AuthShell>
  );
}

export function ResetPasswordPage() {
  const token = useEmailToken();
  const [done, setDone] = useState<string>();
  const form = useAuthForm(
    (v) => ({ password: v.password!.length >= 8 ? undefined : "Use at least 8 characters." }),
    async (v) => setDone((await authApi.resetPassword(token!, v.password!)).username),
  );

  if (done !== undefined) {
    return (
      <AuthShell title="Password changed" lead={done ? `Log in as ${done} with your new password.` : "Log in with your new password."}>
        <p className="mt-8 text-center"><Link to="/login" className={linkClass}>Log in</Link></p>
      </AuthShell>
    );
  }
  if (!token || badLink(form.failure)) {
    return (
      <AuthShell title="This link no longer works" lead="Reset links work once and expire." footer={toLogin}>
        <p className="mt-8 text-center"><Link to="/forgot-password" className={linkClass}>Send a new link</Link></p>
      </AuthShell>
    );
  }
  return (
    <AuthShell title="Choose a new password" footer={toLogin}>
      <form {...form.props}>
        <Field label="New password" error={form.errors.password} hint="At least 8 characters.">
          <PasswordInput name="password" autoComplete="new-password" maxLength={128} />
        </Field>
        {form.failure && <Notice>{failureText(form.failure)}</Notice>}
        <SubmitButton busy={form.busy} busyLabel="Saving…">Change Password</SubmitButton>
      </form>
    </AuthShell>
  );
}
