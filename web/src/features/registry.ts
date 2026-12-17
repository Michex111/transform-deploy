import type { ComponentType } from "react";
import type { PlanFeature } from "../api/types";

/**
 * A service page. Adding one is two steps: a folder under src/features with a `feature`
 * export, and one line in features/index.ts. The service layout builds its navigation and its
 * routes from the list, so nothing else changes.
 */
export interface Feature {
  id: string;
  section: SectionId;
  label: string;
  /** Path below /orgs/$org/services/$serviceEnvId. */
  path: string;
  component: ComponentType;
  /** A plan flag that must be on; otherwise the page shows an upgrade prompt instead. */
  requires?: PlanFeature;
  /** An agent capability the service's host must have; shown as unavailable otherwise. */
  capability?: string;
}

export type SectionId = "core" | "monitor" | "manage" | "actions";

export const sections: { id: SectionId; label: string }[] = [
  { id: "core", label: "Core" },
  { id: "monitor", label: "Monitor" },
  { id: "manage", label: "Manage" },
  { id: "actions", label: "Direct actions" },
];

export interface NavSection {
  id: SectionId;
  label: string;
  items: Feature[];
}

/** Groups features into the navigation, in section order, leaving out empty sections. */
export function buildNav(features: readonly Feature[]): NavSection[] {
  return sections
    .map((s) => ({ ...s, items: features.filter((f) => f.section === s.id) }))
    .filter((s) => s.items.length > 0);
}

/** Refuses a registry that would produce clashing routes or links, at startup rather than at click time. */
export function validateFeatures(features: readonly Feature[]): void {
  const ids = new Set<string>();
  const paths = new Set<string>();
  for (const f of features) {
    if (ids.has(f.id)) throw new Error(`feature id "${f.id}" is registered twice`);
    if (paths.has(f.path)) throw new Error(`feature path "${f.path}" is registered twice`);
    if (!/^[a-z][a-z0-9-]*$/.test(f.path)) throw new Error(`feature path "${f.path}" must be a lower-case segment`);
    ids.add(f.id);
    paths.add(f.path);
  }
}
