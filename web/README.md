# Transform dashboard

React, Vite and TypeScript single-page app for the control plane. It lives beside `control-plane/`,
`cli/` and `core/`; the control plane embeds the built bundle (`make build-web` in `control-plane/`)
and serves it at `/`. See "The dashboard" in `../control-plane/README.md`.

```bash
npm ci
npm run dev        # :5173, proxies /api and /auth to CP_DEV_TARGET (default http://127.0.0.1:8080)
npm run typecheck
npm test           # vitest, in tests/
npm run build      # into dist/
npm run gen:api    # regenerate src/api/schema.d.ts from ../control-plane/api/openapi.yaml
```

Needs Node 22. Tests are in `tests/`, never beside the code in `src/`.
