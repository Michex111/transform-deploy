/**
 * What the settings pages hold, so Find can answer "sleep" or "delete project" with the page that has it.
 * `page` is the path under the scope's settings; extra words go after the title.
 */
export const SETTINGS_CARDS: Record<"org" | "project" | "service" | "account", { title: string; page: string; admin?: boolean; keywords?: string }[]> = {
  org: [
    { title: "Organization Name", page: "" },
    { title: "Organization Slug", page: "", keywords: "url" },
    { title: "Organization ID", page: "" },
    { title: "Delete Team", page: "" },
    { title: "Current plan", page: "billing", admin: true, keywords: "upgrade pro subscription" },
    { title: "Payment method", page: "billing", admin: true, keywords: "card" },
    { title: "Billing email", page: "billing", admin: true },
    { title: "Monthly spend limit", page: "spend", admin: true, keywords: "budget cost" },
    { title: "Require verified commits", page: "security", admin: true, keywords: "signed gpg" },
    { title: "Access tokens", page: "security", admin: true, keywords: "revoke" },
    { title: "Log Drains", page: "log-drains", admin: true, keywords: "export http" },
    { title: "Protect non-production deployments", page: "protection", admin: true, keywords: "password" },
  ],
  project: [
    { title: "Project Name", page: "", keywords: "rename" },
    { title: "Commit Status", page: "", keywords: "github check" },
    { title: "Pause Project", page: "", keywords: "stop suspend" },
    { title: "Trusted Addresses", page: "", keywords: "ip allow" },
    { title: "Automation Bypass", page: "", keywords: "secret ci" },
    { title: "Shareable Link", page: "" },
    { title: "Repository", page: "", keywords: "github git" },
    { title: "Default Branch", page: "" },
    { title: "Configuration File", page: "", keywords: "transform.yaml" },
    { title: "Project ID", page: "" },
    { title: "Archive Project", page: "" },
    { title: "Delete Project", page: "" },
    { title: "Deployment Protection", page: "", keywords: "password" },
  ],
  service: [
    { title: "Service environment ID", page: "" },
    { title: "Health check", page: "", keywords: "health.path health.timeout" },
    { title: "Sleep when idle", page: "runtime", keywords: "wake always on" },
    { title: "Instances and size", page: "runtime", keywords: "run.instances run.instance_type scale" },
    { title: "Port and command", page: "runtime", keywords: "run.port run.command" },
    { title: "Branch", page: "environment" },
    { title: "Automatic deploys", page: "environment" },
    { title: "Suspend service", page: "advanced", keywords: "pause stop" },
    { title: "Delete service", page: "advanced" },
  ],
  account: [
    { title: "Profile", page: "settings", keywords: "name username" },
    { title: "Default team", page: "settings" },
  ],
};
