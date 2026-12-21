import { useMe } from "@/api/hooks";
import type { Role } from "@/api/types";

const RANK: Record<Role, number> = { viewer: 0, developer: 1, admin: 2, owner: 3 };
export const ROLES: Role[] = ["viewer", "developer", "admin", "owner"];

/** Does `role` reach at least `min`? (viewer < developer < admin < owner) */
export const atLeast = (role: Role | undefined, min: Role) => !!role && RANK[role] >= RANK[min];

/** The signed-in user's role in an organization (undefined until `me` loads). */
export function useRole(org: string | undefined): Role | undefined {
  return useMe().data?.orgs.find((m) => m.org.slug === org)?.role;
}
