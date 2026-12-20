/**
 * Blob stores: object storage owned by the organization. A store is *connected* to projects; connecting writes two
 * environment variables (`<PREFIX>_STORE_ID` and, unless left out, a secret `<PREFIX>_READ_WRITE_TOKEN`) into every service of
 * the project, which is how code finds the store.
 */
export type BlobAccess = "private" | "public";
export interface BlobRegion {
  id: string;
  label: string;
}
export interface BlobLimits {
  storage_bytes: number;
  simple_ops: number;
  advanced_ops: number;
  transfer_bytes: number;
}
export interface BlobConnection {
  id: string;
  project_id: string;
  project_name: string;
  prefix: string;
  /** The environments of the project's services the variables went into. */
  environments: string[];
  /** The variable names written. */
  vars: string[];
}
export interface BlobStore {
  id: string;
  name: string;
  region: string;
  access: BlobAccess;
  created_at: string;
  token_rotated_at: string | null;
  size: number;
  objects: number;
  /** Calls this month: list and head are simple; put, copy and delete are advanced. */
  simple_ops: number;
  advanced_ops: number;
  transfer_bytes: number;
  limits: BlobLimits;
  connections: BlobConnection[];
}
export interface BlobObject {
  pathname: string;
  size: number;
  content_type: string;
  uploaded_at: string;
  url: string;
}
export interface BlobListing {
  prefix: string;
  /** Sub-folders one level down, each ending in `/`. */
  folders: string[];
  items: BlobObject[];
}

export const STORE_NAME = /^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$/;
export const PREFIX = /^[A-Z][A-Z0-9_]{0,31}$/;
export const FOLDER = /^[^/\\?#*]+(\/[^/\\?#*]+)*$/;
export const storeNameError = (n: string) => (STORE_NAME.test(n) ? undefined : "Use up to 32 letters, numbers, - and _, starting with a letter or number.");
export const prefixError = (p: string) => (PREFIX.test(p) ? undefined : "Use capital letters, numbers and _, starting with a letter (like BLOB or ASSETS).");
export const folderError = (f: string) => (FOLDER.test(f.trim()) ? undefined : "A folder name cannot be empty or contain \\ ? # or *.");
/** The variables a connection writes. */
export const varsFor = (prefix: string, token = true) => [`${prefix}_STORE_ID`, ...(token ? [`${prefix}_READ_WRITE_TOKEN`] : [])];
export const DELETE_PHRASE = "delete my blob";

export const ACCESS: { value: BlobAccess; title: string; description: string }[] = [
  { value: "private", title: "Private (Recommended)", description: "Blobs require a token to read. Use this for sensitive data." },
  { value: "public", title: "Public", description: "Use this for assets like images and documents. Anyone with the URL can access them." },
];

/** What the quickstart shows, by tab. The SDK is the package that reads the two variables. */
export const quickstart = (prefix = "BLOB") => ({
  "Create Private Blob": `import { put } from "@transform/blob";\n\nconst blob = await put("reports/q3.pdf", file, {\n  access: "private",\n});\n\nconsole.log(blob.url);`,
  "Serve Private Blob": `import { get } from "@transform/blob";\n\nexport async function GET(req: Request) {\n  const blob = await get("reports/q3.pdf");\n  return new Response(blob.stream, { headers: { "content-type": blob.contentType } });\n}`,
  ".env.local": `${prefix}_STORE_ID=<store id>\n${prefix}_READ_WRITE_TOKEN=<token>`,
});
export const FRAMEWORKS = ["Next.js", "SvelteKit", "Remix", "Astro", "Nuxt", "Node.js", "Other"] as const;
