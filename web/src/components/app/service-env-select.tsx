import { Layers } from "lucide-react";
import { Select } from "@/components/ui/select";
import type { ServiceEnv } from "@/api/types";
import { serviceEnvLabel } from "@/lib/useServiceEnv";

export function ServiceEnvSelect({ envs, value, onChange }: { envs: ServiceEnv[]; value?: string; onChange: (id: string) => void }) {
  return (
    <Select
      label="Service and environment"
      icon={<Layers className="size-4 text-muted" strokeWidth={1.5} />}
      value={value}
      onChange={onChange}
      options={envs.map((e) => ({ value: e.id, label: serviceEnvLabel(e), hint: e.service_type }))}
    />
  );
}
