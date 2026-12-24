import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { BlobAccess, BlobAccessKey, BlobConnection, BlobConnectionInput, BlobCredentials, BlobEnvLocal, BlobListing, BlobObject, BlobRegion, BlobStore, BlobToken, TokenKind } from "@/lib/blob";
import { timeWindow } from "@/lib/timerange";
import { del, get, patch, post, putFile, qs } from "./client";

const base = (org: string) => `/api/v1/orgs/${encodeURIComponent(org)}`;

export const useBlobRegions = (org: string) => useQuery({ queryKey: ["blob", org, "regions"], enabled: !!org, staleTime: 3_600_000, queryFn: () => get<{ items: BlobRegion[] }>(`${base(org)}/blob-regions`).then((r) => r.items) });
/** Every store of the org, or only those connected to `project`. */
export const useStores = (org: string, project?: string) => useQuery({ queryKey: ["blob", org, "stores", project ?? ""], enabled: !!org, queryFn: () => get<{ items: BlobStore[]; limit: number }>(`${base(org)}/stores${project ? `?project=${project}` : ""}`) });
export const useStore = (org: string, id: string) => useQuery({ queryKey: ["blob", org, "store", id], enabled: !!org && !!id, queryFn: () => get<BlobStore>(`${base(org)}/stores/${id}`) });

export interface NewStore {
  name: string;
  region: string;
  access: BlobAccess;
  connect?: BlobConnectionInput;
}
/** Anything that changes a store, its connections or the variables of a project refreshes what shows them. */
export function useStoreMutations(org: string, id?: string) {
  const qc = useQueryClient();
  const done = () => Promise.all([qc.invalidateQueries({ queryKey: ["blob", org] }), qc.invalidateQueries({ queryKey: ["env", org] }), qc.invalidateQueries({ queryKey: ["audit", org] })]);
  const s = `${base(org)}/stores/${id}`;
  return {
    create: useMutation({ mutationFn: (b: NewStore) => post<BlobStore>(`${base(org)}/stores`, b), onSuccess: done }),
    rename: useMutation({ mutationFn: (name: string) => patch<BlobStore>(s, { name }), onSuccess: done }),
    setAccess: useMutation({ mutationFn: (access: BlobAccess) => patch<BlobStore>(s, { access }), onSuccess: done }),
    remove: useMutation({ mutationFn: (confirm: string[]) => del(s, { confirm }), onSuccess: done }),
    rotate: useMutation({ mutationFn: (delay_days: number) => post<{ rotated_at: string; old_token_valid_until: string | null }>(`${s}/rotate`, { delay_days }), onSuccess: done }),
    connect: useMutation({ mutationFn: (b: BlobConnectionInput) => post<BlobConnection>(`${s}/connections`, b), onSuccess: done }),
    connectTo: useMutation({ mutationFn: ({ store, ...b }: BlobConnectionInput & { store: string }) => post<BlobConnection>(`${base(org)}/stores/${store}/connections`, b), onSuccess: done }),
    prefix: useMutation({ mutationFn: (b: { cid: string; prefix: string }) => patch<BlobConnection>(`${s}/connections/${b.cid}`, { prefix: b.prefix }), onSuccess: done }),
    disconnect: useMutation({ mutationFn: (cid: string) => del(`${s}/connections/${cid}`), onSuccess: done }),
  };
}

/** The S3 access keys and tokens of a store, with only the last four characters of each secret. */
export const useBlobCredentials = (org: string, id: string) => useQuery({ queryKey: ["blob", org, "credentials", id], enabled: !!org && !!id, queryFn: () => get<BlobCredentials>(`${base(org)}/stores/${id}/credentials`) });
/** Creating a key or token returns its secret once; revoking marks it revoked. Each refreshes the list. */
export function useCredentialMutations(org: string, id: string) {
  const qc = useQueryClient();
  const done = () => Promise.all([qc.invalidateQueries({ queryKey: ["blob", org, "credentials", id] }), qc.invalidateQueries({ queryKey: ["audit", org] })]);
  const s = `${base(org)}/stores/${id}`;
  return {
    createKey: useMutation({ mutationFn: (name: string) => post<{ key: BlobAccessKey; secret_access_key: string }>(`${s}/access-keys`, { name }), onSuccess: done }),
    revokeKey: useMutation({ mutationFn: (kid: string) => del(`${s}/access-keys/${kid}`), onSuccess: done }),
    createToken: useMutation({ mutationFn: (b: { kind: TokenKind; name?: string; expires_in_days: number | null }) => post<{ token: BlobToken; value: string }>(`${s}/tokens`, b), onSuccess: done }),
    revokeToken: useMutation({ mutationFn: (tid: string) => del(`${s}/tokens/${tid}`), onSuccess: done }),
    envLocal: useMutation({ mutationFn: (b: { prefix: string; token_kind: TokenKind; s3: boolean }) => post<BlobEnvLocal>(`${s}/env-local`, b), onSuccess: done }),
  };
}

export const useBlobs = (org: string, id: string, prefix: string, q: string) => useQuery({ queryKey: ["blob", org, "objects", id, prefix, q], enabled: !!org && !!id, queryFn: () => get<BlobListing>(`${base(org)}/stores/${id}/blobs?prefix=${encodeURIComponent(prefix)}${q ? `&q=${encodeURIComponent(q)}` : ""}`) });
export function useBlobMutations(org: string, id: string) {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: ["blob", org] });
  const s = `${base(org)}/stores/${id}`;
  return {
    // The file's bytes, named by `pathname`; the server guesses the type from the name when the browser does not know it.
    upload: useMutation({ mutationFn: ({ pathname, file }: { pathname: string; file: File }) => putFile<BlobObject>(`${s}/blobs${qs({ pathname, content_type: file.type })}`, file), onSuccess: done }),
    remove: useMutation({ mutationFn: (pathname: string) => del(`${s}/blobs?pathname=${encodeURIComponent(pathname)}`), onSuccess: done }),
    folder: useMutation({ mutationFn: (path: string) => post(`${s}/folders`, { path }), onSuccess: done }),
  };
}

export interface BlobUsage {
  from: number;
  to: number;
  series: { t: number; simple: number; advanced: number; transfer_in: number; transfer_out: number }[];
  stores: { id: string; name: string; size: number; simple: number; advanced: number; transfer_in: number; transfer_out: number; series: number[] }[];
}
export const useBlobUsage = (org: string, range: { value: string; since?: string; until?: string }, project?: string) => {
  const w = timeWindow(range.value, range.since, range.until);
  const from = Math.floor(w.from / 60_000) * 60;
  const to = Math.floor(w.to / 60_000) * 60;
  return useQuery({ queryKey: ["blob", org, "usage", from, to, project ?? ""], enabled: !!org, queryFn: () => get<BlobUsage>(`${base(org)}/blob-usage?from=${from}&to=${to}${project ? `&project=${project}` : ""}`) });
};
