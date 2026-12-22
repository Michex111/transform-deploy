import { useQueryClient } from "@tanstack/react-query";
import { Link, useRouter } from "@tanstack/react-router";
import { useState } from "react";
import { ApiError, post } from "@/api/client";
import { useMe } from "@/api/hooks";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { AuthShell, failureText, linkClass, Notice, SubmitButton, useAuthForm } from "@/features/auth/shell";

/** The URL name suggested for a team name: a DNS label, because it is part of every service's hostname. */
export const slugFor = (name: string) =>
  name.normalize("NFKD").replace(/[\u0300-\u036f]/g, "").toLowerCase()
    .replace(/[^a-z0-9]+/g, "-").replace(/^[^a-z]+/, "").slice(0, 30).replace(/-+$/, "");

const SLUG = /^[a-z][a-z0-9-]*[a-z0-9]$/;
const slugRule = "3 to 30 lowercase letters, numbers and single hyphens, starting with a letter.";
const refusals: Record<string, string> = { slug_taken: "That URL is already in use. Pick another.", slug_reserved: "That URL is reserved. Pick another." };

/** Where a new account makes its first team: without one there is no dashboard to open. */
export function NewTeamPage() {
  const me = useMe().data;
  const qc = useQueryClient();
  const router = useRouter();
  const [slug, setSlug] = useState("");
  const [typed, setTyped] = useState(false);
  const first = !me?.orgs.length;
  const form = useAuthForm(
    (v) => ({
      name: v.name ? undefined : "Enter a name for your team.",
      slug: v.slug!.length >= 3 && SLUG.test(v.slug!) && !v.slug!.includes("--") ? undefined : slugRule,
    }),
    async (v) => {
      try {
        await post("/api/v1/orgs", { name: v.name, slug: v.slug });
      } catch (e) {
        const why = e instanceof ApiError && e.code ? refusals[e.code] : undefined;
        if (e instanceof ApiError && why) throw new ApiError(e.status, e.title, why, e.code, [{ field: "slug", message: why }]);
        throw e;
      }
      qc.clear();
      router.history.push(`/${v.slug}`);
    },
  );
  return (
    <AuthShell
      title={first ? "Create your team" : "Create a team"}
      lead="A team holds your projects and the people who work on them."
      footer={<>{first ? "Waiting on an invitation?" : "Changed your mind?"} <Link to="/account" className={linkClass}>Go to your account</Link></>}
    >
      <form {...form.props}>
        <Field label="Team name" error={form.errors.name}>
          <Input name="name" autoComplete="organization" maxLength={100} wrapperClassName="h-10" onChange={(e) => { if (!typed) setSlug(slugFor(e.target.value)); }} />
        </Field>
        <Field label="Team URL" error={form.errors.slug} hint="Part of your services' addresses.">
          <Input name="slug" autoCapitalize="none" spellCheck={false} maxLength={30} wrapperClassName="h-10" value={slug} onChange={(e) => { setTyped(true); setSlug(e.target.value.toLowerCase()); }} />
        </Field>
        {form.failure && <Notice>{failureText(form.failure)}</Notice>}
        <SubmitButton busy={form.busy} busyLabel="Creating team…">Create Team</SubmitButton>
      </form>
    </AuthShell>
  );
}
