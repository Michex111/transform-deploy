import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useParams, useRouter } from "@tanstack/react-router";
import { BookOpen, Ellipsis, History, Home, LifeBuoy, LogOut, Settings } from "lucide-react";
import { useOrgPlan } from "@/api/org";
import { paths } from "@/lib/paths";
import { api } from "@/api/client";
import { useMe } from "@/api/hooks";
import { MOCK } from "@/api/mock-flag";
import type { Role } from "@/api/types";
import { Segmented } from "@/components/ui/segmented";
import { ROLES } from "@/lib/roles";
import { Button } from "@/components/ui/button";
import { Menu, MenuContent, MenuItem, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { Avatar } from "./avatar";
import { NotificationsBell } from "./notifications";
import { ThemeSegmented } from "./theme-toggle";

/** Control-plane health for the menu's status line. */
function useHealth() {
  return useQuery({
    queryKey: ["healthz"],
    queryFn: async () => (await fetch("/healthz").catch(() => null))?.ok === true,
    refetchInterval: 60_000,
    staleTime: 30_000,
    retry: false,
  });
}

export function UserRow() {
  const me = useMe().data;
  const health = useHealth();
  const navigate = useNavigate();
  const router = useRouter();
  const qc = useQueryClient();
  const { org } = useParams({ strict: false }) as { org?: string };
  const slug = org ?? me?.orgs[0]?.org.slug ?? "";
  const hobby = useOrgPlan(slug).data?.plan.id === "hobby";
  const go = (href: string) => () => router.history.push(href);

  async function signOut() {
    try {
      await api("DELETE", "/api/v1/session");
    } finally {
      qc.clear();
      void navigate({ to: "/login", search: {} });
    }
  }

  return (
    <div className="flex h-14 shrink-0 items-center gap-2 px-3">
      <Avatar name={me?.user.display_name ?? "?"} size={24} />
      <span className="min-w-0 flex-1 truncate tracking-[var(--tracking-ui)]">{me?.user.username}</span>
      <NotificationsBell />
      <Menu>
        <MenuTrigger asChild>
          <Button variant="ghost" size="icon" aria-label="Account menu"><Ellipsis strokeWidth={1.5} /></Button>
        </MenuTrigger>
        <MenuContent side="top" align="start" className="w-72">
          <div className="px-2 pb-2 pt-1">
            <div className="font-medium">{me?.user.display_name}</div>
            <div className="text-muted">{me?.user.email}</div>
          </div>
          <MenuSeparator />
          <MenuItem onSelect={go(paths.account())}>Account Settings <Settings strokeWidth={1.5} /></MenuItem>
          <div className="flex h-9 items-center justify-between px-2">
            <span>Theme</span>
            <ThemeSegmented />
          </div>
          <MenuSeparator />
          <MenuItem onSelect={go("/home")}>Home Page <Home strokeWidth={1.5} /></MenuItem>
          <MenuItem onSelect={go("/changelog")}>Changelog <History strokeWidth={1.5} /></MenuItem>
          <MenuItem onSelect={go("/help")}>Help <LifeBuoy strokeWidth={1.5} /></MenuItem>
          <MenuItem onSelect={go("/docs")}>Docs <BookOpen strokeWidth={1.5} /></MenuItem>
          {MOCK && (
            <>
              <MenuSeparator />
              <div className="px-2 pb-1 pt-1">
                <div className="mb-1.5 text-xs text-muted">Mock role (development only)</div>
                <Segmented
                  fill
                  label="Mock role"
                  value={me?.orgs[0]?.role ?? "owner"}
                  options={ROLES.map((r) => ({ value: r, label: r[0]!.toUpperCase() + r.slice(1) }))}
                  onChange={(r: Role) => {
                    // refetch `me` and everything the role changes
                    void import("@/api/mock").then((m) => {
                      m.setMockRole(r);
                      return qc.invalidateQueries();
                    });
                  }}
                />
              </div>
            </>
          )}
          <MenuSeparator />
          <MenuItem onSelect={() => void signOut()}>
            Log Out <LogOut strokeWidth={1.5} />
          </MenuItem>
          {hobby && slug && (
            <>
              <MenuSeparator />
                            <MenuItem onSelect={go(paths.billing(slug))} className="h-8 justify-center bg-[var(--ds-gray-1000)] font-medium text-[var(--ds-bg-100)] data-[highlighted]:bg-[var(--ds-gray-900)] [&_svg]:text-[var(--ds-bg-100)]">Upgrade to Pro</MenuItem>
            </>
          )}
          <MenuSeparator />
          <div className="flex h-8 items-center gap-2 px-2 text-xs" role="status">
            <span aria-hidden className={health.data === false ? "size-1.5 rounded-full bg-amber" : "size-1.5 rounded-full bg-blue"} />
            <span className={health.data === false ? "text-amber" : "text-blue-text"}>{health.data === false ? "Control plane unreachable" : "All systems normal."}</span>
          </div>
        </MenuContent>
      </Menu>
    </div>
  );
}
