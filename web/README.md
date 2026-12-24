# Transform dashboard

React 19, Vite, TypeScript, Tailwind v4, TanStack Router and Query. Design spec and study notes: [DESIGN.md](DESIGN.md).

```bash
npm install
npm run dev:mock   # no backend needed: an in-browser mock control plane (src/api/mock.ts); any sign-in button signs in
npm run dev        # talks to a real control plane (CP_DEV_TARGET, default http://127.0.0.1:8080) for /api (WebSockets too), /auth, /blob and /protection
npm run gen:api    # regenerate src/api/schema.d.ts from ../control-plane/api/openapi.yaml
npm run docs:api   # regenerate ../control-plane/api/API_REFERENCE.md from the same file
npm run typecheck && npm test && npm run build
```

Pages: `/login`, `/signup`, `/design` (component showcase), `/:org` (projects), `/:org/p/:project` (overview),
`.../deployments`, `.../deployments/:id` (details and build log, live while the build runs), `.../logs` (runtime logs),
`.../metrics`. Tests live in `tests/`.

## For whoever works on the control plane next

The API contract is [../control-plane/api/openapi.yaml](../control-plane/api/openapi.yaml) (readable: [API_REFERENCE.md](../control-plane/api/API_REFERENCE.md)). To add an endpoint: add the mock route, add the operation to the spec (tag it `planned` and set `x-status: planned` while the Go server answers it with a 501 stub), run `npm run gen:api` and `npm run docs:api`; `tests/contract` fails if the mock and the spec disagree. [API_REQUESTS.md](API_REQUESTS.md) lists what the dashboard expects from the API that the control plane doesn't serve yet
(today: the org usage endpoint that feeds the Usage page's meters), with the exact contract and where the data already lives.
