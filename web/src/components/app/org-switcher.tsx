import { useNavigate, useParams } from "@tanstack/react-router";
import { ChevronsUpDown, Plus } from "lucide-react";
import { useMe } from "@/api/hooks";
import { Menu, MenuContent, MenuItem, MenuLabel, MenuTrigger } from "@/components/ui/menu";
import { Avatar } from "./avatar";

export function OrgSwitcher() {
  const { org } = useParams({ strict: false }) as { org?: string };
  const me = useMe().data;
  const orgs = me?.orgs ?? [];
  // The account pages belong to no team: keep showing the one the person would go back to.
  const current = (orgs.find((m) => m.org.slug === org) ?? (org ? undefined : (orgs.find((m) => m.org.slug === me?.default_org) ?? orgs[0])))?.org;
  const navigate = useNavigate();
  return (
    <Menu>
      <MenuTrigger asChild>
        <button className="flex h-9 min-w-0 flex-1 items-center gap-2 rounded-md px-2 hover:bg-hover" aria-label="Switch organization">
          <Avatar name={current?.name ?? "?"} />
          <span className="truncate font-medium tracking-[var(--tracking-ui)]">{current?.name ?? "Organization"}</span>
          <ChevronsUpDown className="ml-auto size-4 shrink-0 text-muted" strokeWidth={1.5} />
        </button>
      </MenuTrigger>
      <MenuContent align="start" className="w-60">
        <MenuLabel>Organizations</MenuLabel>
        {orgs.map((m) => (
          <MenuItem key={m.org.id} onSelect={() => void navigate({ to: "/$org", params: { org: m.org.slug } })}>
            <span className="flex items-center gap-2"><Avatar name={m.org.name} />{m.org.name}</span>
            <span className="text-xs text-muted">{m.role}</span>
          </MenuItem>
        ))}
        <MenuItem onSelect={() => void navigate({ to: "/new-team" })}>
          <span className="flex items-center gap-2"><Plus className="size-4 text-muted" strokeWidth={1.5} />Create Team</span>
        </MenuItem>
      </MenuContent>
    </Menu>
  );
}
