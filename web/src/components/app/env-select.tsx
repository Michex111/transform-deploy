import { Select } from "@/components/ui/select";

/** "All Environments" or one of the project's environments (production, staging…). `undefined` means all. */
export function EnvSelect({ envs, value, onChange }: { envs: string[]; value?: string; onChange: (v?: string) => void }) {
  return (
    <Select
      label="Environment"
      value={value ?? "all"}
      onChange={(v) => onChange(v === "all" ? undefined : v)}
      options={[{ value: "all", label: "All Environments" }, ...envs.map((e) => ({ value: e, label: e }))]}
      className="min-w-44 justify-between capitalize"
    />
  );
}
