import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { del, get, post, put, patch } from "./client";
import { meQuery } from "./hooks";
import type { Identity, IdentityProvider, Invite, Me, NotificationPrefs, PersonalToken } from "./types";

/** Everything about the signed-in person, outside any team: tokens, invitations, linked logins, notification preferences. */
export const usePersonalTokens = () => useQuery({ queryKey: ["account", "tokens"], queryFn: () => get<{ items: PersonalToken[] }>("/api/v1/me/tokens").then((r) => r.items) });
export function usePersonalTokenMutations() {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: ["account", "tokens"] });
  return {
    create: useMutation({ mutationFn: (b: { name: string; scope: string; expires_in_days: number | null }) => post<{ token: PersonalToken; value: string }>("/api/v1/me/tokens", b), onSuccess: done }),
    remove: useMutation({ mutationFn: (id: string) => del(`/api/v1/me/tokens/${id}`), onSuccess: done }),
  };
}

export const useInvites = () => useQuery({ queryKey: ["account", "invites"], queryFn: () => get<{ items: Invite[] }>("/api/v1/me/invites").then((r) => r.items) });
export function useInviteMutations() {
  const qc = useQueryClient();
  const done = () => Promise.all([qc.invalidateQueries({ queryKey: ["account", "invites"] }), qc.invalidateQueries({ queryKey: meQuery.queryKey })]);
  return {
    accept: useMutation({ mutationFn: (id: string) => post<Me>(`/api/v1/invites/${id}/accept`), onSuccess: done }),
    decline: useMutation({ mutationFn: (id: string) => post(`/api/v1/invites/${id}/decline`), onSuccess: done }),
  };
}

export const useIdentities = () => useQuery({ queryKey: ["account", "identities"], queryFn: () => get<{ items: Identity[]; available: IdentityProvider[] }>("/api/v1/me/identities") });
export function useIdentityMutations() {
  const qc = useQueryClient();
  // Linking GitHub changes what `me` says, which the import page waits on.
  const done = () => Promise.all([qc.invalidateQueries({ queryKey: ["account", "identities"] }), qc.invalidateQueries({ queryKey: ["me"] })]);
  return {
    link: useMutation({ mutationFn: (p: IdentityProvider) => post<{ url: string | null }>(`/api/v1/me/identities/${p}`), onSuccess: done }),
    unlink: useMutation({ mutationFn: (p: IdentityProvider) => del(`/api/v1/me/identities/${p}`), onSuccess: done }),
  };
}

export const useNotificationPrefs = () => useQuery({ queryKey: ["account", "prefs"], queryFn: () => get<{ prefs: NotificationPrefs }>("/api/v1/me/notification-prefs").then((r) => r.prefs) });
export function useSetNotificationPrefs() {
  const qc = useQueryClient();
  return useMutation({ mutationFn: (prefs: NotificationPrefs) => put<{ prefs: NotificationPrefs }>("/api/v1/me/notification-prefs", { prefs }), onSuccess: (r) => qc.setQueryData(["account", "prefs"], r.prefs) });
}

export function useAccountMutations() {
  const qc = useQueryClient();
  return {
    setDefaultOrg: useMutation({ mutationFn: (default_org: string | null) => patch<Me>("/api/v1/me", { default_org }), onSuccess: (me) => qc.setQueryData(meQuery.queryKey, me) }),
    remove: useMutation({ mutationFn: (confirm: string) => del("/api/v1/me", { confirm }) }),
  };
}
