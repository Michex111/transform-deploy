import { Link, useParams, useRouter, type ErrorComponentProps } from "@tanstack/react-router";
import { FileQuestion, TriangleAlert } from "lucide-react";
import { Button } from "@/components/ui/button";

function Page({ icon, title, children, actions }: { icon: React.ReactNode; title: string; children: React.ReactNode; actions: React.ReactNode }) {
  return (
    <div className="flex min-h-[60vh] flex-col items-center justify-center px-6 py-14 text-center">
      <div className="mb-4 flex size-10 items-center justify-center rounded-md bg-surface shadow-card [&_svg]:size-5 [&_svg]:text-muted">{icon}</div>
      <h1 className="text-2xl font-semibold leading-8 tracking-[var(--tracking-title)]">{title}</h1>
      <p className="mt-1 max-w-md text-muted">{children}</p>
      <div className="mt-5 flex items-center gap-2">{actions}</div>
    </div>
  );
}

/** An address inside the app that nothing answers. It shows in the page area, so the sidebar stays. */
export function NotFoundPage() {
  const router = useRouter();
  const { org } = useParams({ strict: false }) as { org?: string };
  return (
    <Page icon={<FileQuestion strokeWidth={1.5} />} title="Page not found" actions={
      <>
        <Button variant="secondary" onClick={() => router.history.back()}>Go back</Button>
        <Button asChild variant="primary"><Link to={org ? "/$org" : "/"} params={org ? { org } : undefined}>{org ? "Go to Projects" : "Go home"}</Link></Button>
      </>
    }>
      There is nothing at this address. It may have moved, or the link may be wrong.
    </Page>
  );
}

/** A page that threw while rendering or loading. */
export function ErrorPage({ error, reset }: ErrorComponentProps) {
  const router = useRouter();
  return (
    <Page icon={<TriangleAlert strokeWidth={1.5} />} title="Something went wrong" actions={
      <>
        <Button variant="secondary" onClick={() => router.history.back()}>Go back</Button>
        <Button variant="primary" onClick={reset}>Try again</Button>
      </>
    }>
      {error instanceof Error && error.message ? error.message : "An unexpected error stopped this page from loading."}
    </Page>
  );
}
