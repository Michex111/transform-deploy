/** What a project is called: its own name, else its repository's. */
export const projectName = (p: { full_name: string; display_name?: string | null }) => p.display_name || (p.full_name.split("/")[1] ?? p.full_name);
