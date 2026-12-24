import { LoadErrorCard } from "@/components/app/load-error";
import { useParams } from "@tanstack/react-router";
import { Plus, Sparkles } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { useRouteMutations, useRoutes } from "@/api/cdn";
import { ActionBuilder, ConditionBuilder } from "@/components/app/condition-builder";
import { PageHeader } from "@/components/app/page-header";
import { Button } from "@/components/ui/button";
import { CopyButton } from "@/components/ui/copy-button";
import { InfoDialog } from "@/components/ui/confirm";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { Tooltip } from "@/components/ui/tooltip";
import { defaultAction, newCondition, type Groups } from "@/lib/conditions";
import { ROUTE_ACTIONS, ROUTE_ATTRS, routeError, type RoutingRule } from "@/lib/cdn";
import { NavLink } from "@/components/app/nav-link";
import { useCdn, type Cdn } from "./shared";

type Draft = Omit<RoutingRule, "id">;
const fresh = (): Draft => ({ name: "New Rule", description: "", enabled: true, conditions: [[newCondition("path")]], case_sensitive: false, actions: [defaultAction(ROUTE_ACTIONS[1]!)] });

function Editor({ cdn, existing }: { cdn: Cdn; existing?: RoutingRule }) {
  const m = useRouteMutations(cdn.org, cdn.se);
  const [r, setR] = useState<Draft>(() => (existing ? { name: existing.name, description: existing.description, enabled: existing.enabled, conditions: existing.conditions, case_sensitive: existing.case_sensitive, actions: existing.actions } : fresh()));
  const [shown, setShown] = useState(false);
  const [code, setCode] = useState(false);
  const error = routeError(r);
  const back = () => cdn.go("routing");
  const save = async () => {
    setShown(true);
    if (error) return;
    try {
      await (existing ? m.update.mutateAsync({ ...r, id: existing.id }) : m.create.mutateAsync(r));
      toast.success(existing ? "Rule saved" : "Rule created");
      back();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "Could not save the rule");
    }
  };
  const json = JSON.stringify({ name: r.name, description: r.description, enabled: r.enabled, case_sensitive: r.case_sensitive, conditions: r.conditions, actions: r.actions }, null, 2);
  const hasPath = r.conditions.some((g) => g.some((c) => c.attr === "path"));
  return (
    <div className="mx-auto max-w-3xl p-6">
      <NavLink href={`${cdn.base}/routing`} className="mb-2 inline-block text-muted hover:text-fg">← All Routes</NavLink>
      <PageHeader title={existing ? "Edit Rule" : "New Rule"} />
      <div className="grid gap-5">
        <div className="flex items-center gap-2 rounded-md bg-surface p-3 shadow-[0_0_0_1px_var(--ds-alpha-400)]">
          <Sparkles className="size-4 text-muted" strokeWidth={1.5} />
          <Input aria-label="Describe the rule" disabled placeholder="Describe what you want to rewrite or redirect…" wrapperClassName="flex-1" />
          <Tooltip content="Not available yet"><span><Button variant="secondary" disabled>Generate Rule</Button></span></Tooltip>
        </div>
        <div className="flex items-center gap-3 text-muted"><span className="h-px flex-1 bg-line" />OR<span className="h-px flex-1 bg-line" /></div>
        <div>
          <div className="mb-2 font-medium">Conditions</div>
          <ConditionBuilder attrs={ROUTE_ATTRS} groups={r.conditions} onChange={(g: Groups) => setR({ ...r, conditions: g })} />
          {hasPath && <div className="mt-3 flex items-center gap-3"><Switch label="Case sensitive" checked={r.case_sensitive} onChange={(v) => setR({ ...r, case_sensitive: v })} /><span>Case Sensitive</span><span className="text-muted">Treat /About and /about as different paths.</span></div>}
        </div>
        <div>
          <div className="mb-2 font-medium">Actions</div>
          <div className="grid gap-2">
            {r.actions.map((a, i) => (
              <ActionBuilder key={i} actions={ROUTE_ACTIONS} value={a} lead={i === 0 ? "Then" : "And"} onChange={(v) => setR({ ...r, actions: r.actions.map((x, j) => (j === i ? v : x)) })} onRemove={r.actions.length > 1 ? () => setR({ ...r, actions: r.actions.filter((_, j) => j !== i) }) : undefined} />
            ))}
          </div>
          <Button variant="secondary" size="sm" className="mt-3" onClick={() => setR({ ...r, actions: [...r.actions, defaultAction(ROUTE_ACTIONS[3]!)] })}><Plus strokeWidth={1.5} /> AND</Button>
        </div>
        <Field label="Name"><Input aria-label="Name" value={r.name} maxLength={64} onChange={(e) => setR({ ...r, name: e.target.value })} /></Field>
        <Field label="Description (Optional)"><Input aria-label="Description" value={r.description} maxLength={200} onChange={(e) => setR({ ...r, description: e.target.value })} /></Field>
        {shown && error && <p role="alert" className="text-red">{error}</p>}
      </div>
      <div className="mt-8 flex items-center justify-between border-t border-line pt-4">
        <Button variant="secondary" onClick={back}>Cancel</Button>
        <div className="flex gap-2">
          <Button variant="secondary" onClick={() => setCode(true)}>View Code</Button>
          <Button variant="primary" disabled={!cdn.canEdit || m.create.isPending || m.update.isPending} onClick={() => void save()}>{existing ? "Save Rule" : "Create Rule"}</Button>
        </div>
      </div>
      <InfoDialog open={code} onOpenChange={setCode} title="Rule as code">
        <pre className="max-h-80 overflow-auto rounded-md bg-active p-3 font-mono text-[13px]">{json}</pre>
        <div className="mt-3 flex justify-end"><CopyButton value={json} label="Copy code" /></div>
      </InfoDialog>
    </div>
  );
}

/** `/cdn/routing/new` and `/cdn/routing/$rid`: a whole page, because a rule can be long. */
export function CdnRouteEditor() {
  const cdn = useCdn();
  const { rid } = useParams({ strict: false }) as { rid?: string };
  const q = useRoutes(cdn.org, cdn.se);
  const existing = rid && rid !== "new" ? q.data?.items.find((x) => x.id === rid) : undefined;
  if (rid && rid !== "new") {
    if (q.isLoadingError) return <div className="mx-auto max-w-3xl p-6"><LoadErrorCard query={q} what="this rule" /></div>;
    if (q.isLoading) return <div className="mx-auto max-w-3xl p-6"><Skeleton className="h-64" /></div>;
    if (!existing) return <div className="mx-auto max-w-3xl p-6"><NavLink href={`${cdn.base}/routing`} className="text-muted hover:text-fg">← All Routes</NavLink><p className="mt-4">That routing rule does not exist.</p></div>;
  }
  return <Editor key={existing?.id ?? "new"} cdn={cdn} existing={existing} />;
}
