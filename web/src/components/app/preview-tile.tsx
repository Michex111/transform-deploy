/** The stand-in for a deployment's screenshot: a soft gradient tile with a caption (there is nothing to capture for a service). */
export function PreviewTile({ caption }: { caption: string }) {
  return (
    <div aria-hidden className="relative flex aspect-[16/10] items-end overflow-hidden rounded-md bg-[var(--ds-gray-100)] p-4 shadow-[inset_0_0_0_1px_var(--ds-ring)]">
      <div className="absolute inset-0 opacity-60 [background:radial-gradient(60%_80%_at_20%_10%,color-mix(in_srgb,var(--ds-blue-700)_35%,transparent),transparent),radial-gradient(50%_60%_at_90%_90%,color-mix(in_srgb,var(--ds-purple-700)_30%,transparent),transparent)]" />
      <div className="relative font-mono text-xs text-muted">{caption}</div>
    </div>
  );
}
