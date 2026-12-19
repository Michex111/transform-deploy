/** URL builders for every page, so routes live in one place (see the URL tree in router.tsx). */
export const paths = {
  org: (o: string) => `/${o}`,
  importProject: (o: string) => `/${o}/new`,
  activity: (o: string) => `/${o}/activity`,
  members: (o: string) => `/${o}/members`,
  usage: (o: string) => `/${o}/usage`,
  audit: (o: string) => `/${o}/audit`,
  orgSettings: (o: string) => `/${o}/settings`,
  project: (o: string, p: string) => `/${o}/p/${p}`,
  service: (o: string, p: string, s: string) => `/${o}/p/${p}/s/${s}`,
  deployments: (o: string, p: string, s: string) => `/${o}/p/${p}/s/${s}/deployments`,
  deployment: (o: string, p: string, s: string, id: string) => `/${o}/p/${p}/s/${s}/deployments/${id}`,
  logs: (o: string, p: string, s: string) => `/${o}/p/${p}/s/${s}/logs`,
  metrics: (o: string, p: string, s: string) => `/${o}/p/${p}/s/${s}/metrics`,
} as const;
