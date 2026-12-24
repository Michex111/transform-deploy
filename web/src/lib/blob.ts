import type { components } from "@/api/schema";

type S = components["schemas"];
/**
 * Blob stores: object storage owned by the organization. A store is *connected* to projects; connecting writes two
 * environment variables (`<PREFIX>_STORE_ID` and, unless left out, a secret `<PREFIX>_READ_WRITE_TOKEN`) into every service of
 * the project, which is how code finds the store.
 */
export type BlobAccess = "private" | "public";
export type BlobRegion = S["BlobRegion"];
export type BlobLimits = S["BlobLimits"];
export type BlobConnection = S["BlobConnection"];
export type BlobStore = S["BlobStore"];
export type BlobObject = S["BlobObject"];
export type BlobListing = S["BlobListing"];
export type BlobAccessKey = S["BlobAccessKey"];
export type BlobToken = S["BlobToken"];
export type BlobCredentials = S["BlobCredentials"];
export type BlobEnvLocal = S["BlobEnvLocal"];
export type BlobConnectionInput = S["BlobConnectionInput"];
export type TokenKind = BlobToken["kind"];

export const STORE_NAME = /^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$/;
export const PREFIX = /^[A-Z][A-Z0-9_]{0,31}$/;
export const FOLDER = /^[^/\\?#*]+(\/[^/\\?#*]+)*$/;
export const storeNameError = (n: string) => (STORE_NAME.test(n) ? undefined : "Use up to 32 letters, numbers, - and _, starting with a letter or number.");
export const prefixError = (p: string) => (PREFIX.test(p) ? undefined : "Use capital letters, numbers and _, starting with a letter (like BLOB or ASSETS).");
export const folderError = (f: string) => (FOLDER.test(f.trim()) ? undefined : "A folder name cannot be empty or contain \\ ? # or *.");
/** What a connection writes: the store id; a token (read-write unless asked otherwise); and, if asked, the S3 trio. */
export interface VarOptions {
  token?: boolean;
  kind?: TokenKind;
  s3?: boolean;
}
export const tokenVar = (prefix: string, kind: TokenKind = "read_write") => `${prefix}_${kind === "read_write" ? "READ_WRITE" : "READ_ONLY"}_TOKEN`;
export const s3Vars = (prefix: string) => [`${prefix}_S3_ENDPOINT`, `${prefix}_ACCESS_KEY_ID`, `${prefix}_SECRET_ACCESS_KEY`];
/** The variables a connection writes, in the order they are listed. */
export const varsFor = (prefix: string, token: boolean | VarOptions = true, kind: TokenKind = "read_write", s3 = false) => {
  const o: Required<VarOptions> = typeof token === "object" ? { token: token.token ?? true, kind: token.kind ?? "read_write", s3: token.s3 ?? false } : { token, kind, s3 };
  return [`${prefix}_STORE_ID`, ...(o.token ? [tokenVar(prefix, o.kind)] : []), ...(o.s3 ? s3Vars(prefix) : [])];
};
/** Which of a connection's variables hold secrets (the API returns no value for them). */
export const isSecretVar = (key: string) => /_(READ_WRITE_TOKEN|READ_ONLY_TOKEN|SECRET_ACCESS_KEY)$/.test(key);
export const TOKEN_KINDS: { value: TokenKind; title: string; description: string }[] = [
  { value: "read_write", title: "Read-write", description: "Can upload, list, read and delete blobs. Use it on the server." },
  { value: "read_only", title: "Read-only", description: "Can list and read blobs, nothing else. Safer for code that only serves files." },
];
export const tokenKindLabel = (k: TokenKind | null) => (k === "read_write" ? "Read-write" : k === "read_only" ? "Read-only" : "None");
/** How a token is shown in lists: its prefix, then only the last four characters. */
export const maskedToken = (t: Pick<BlobToken, "kind" | "hint">) => `trf_blob_${t.kind === "read_write" ? "rw" : "ro"}_••••${t.hint}`;
export const maskedSecret = (hint: string) => `••••••••••••••••${hint}`;
export const EXPIRIES: { value: string; label: string }[] = [{ value: "", label: "Never" }, { value: "7", label: "In 7 days" }, { value: "30", label: "In 30 days" }, { value: "90", label: "In 90 days" }];
export const MAX_ACTIVE_KEYS = 5;
export const DELETE_PHRASE = "delete my blob";

export const ACCESS: { value: BlobAccess; title: string; description: string }[] = [
  { value: "private", title: "Private (Recommended)", description: "Blobs require a token to read. Use this for sensitive data." },
  { value: "public", title: "Public", description: "Use this for assets like images and documents. Anyone with the URL can access them." },
];

/** What the quickstart shows, by tab. The SDK is the package that reads the two variables. */
export const quickstart = (prefix = "BLOB", s3Endpoint = "https://fra1.s3.blob.transform.example", bucket = "<store id>") => ({
  "Create Private Blob": `import { put } from "@transform/blob";\n\nconst blob = await put("reports/q3.pdf", file, {\n  access: "private",\n});\n\nconsole.log(blob.url);`,
  "Serve Private Blob": `import { get } from "@transform/blob";\n\nexport async function GET(req: Request) {\n  const blob = await get("reports/q3.pdf");\n  return new Response(blob.stream, { headers: { "content-type": blob.contentType } });\n}`,
  "S3 (AWS SDK v3)": `import { S3Client, PutObjectCommand } from "@aws-sdk/client-s3";\n\nconst s3 = new S3Client({\n  region: "auto",\n  endpoint: process.env.${prefix}_S3_ENDPOINT, // ${s3Endpoint}\n  forcePathStyle: true,\n  credentials: {\n    accessKeyId: process.env.${prefix}_ACCESS_KEY_ID!,\n    secretAccessKey: process.env.${prefix}_SECRET_ACCESS_KEY!,\n  },\n});\n\nawait s3.send(new PutObjectCommand({ Bucket: "${bucket}", Key: "reports/q3.pdf", Body: file }));`,
  ".env.local": `${prefix}_STORE_ID=<store id>\n${prefix}_READ_WRITE_TOKEN=<token>`,
});
export const FRAMEWORKS = ["Next.js", "SvelteKit", "Remix", "Astro", "Nuxt", "Node.js", "Other"] as const;
