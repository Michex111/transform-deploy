package support

// MonorepoSpec is the transform.yaml of the fixture monorepo: two container
// services that share packages/shared, and one static site.
const MonorepoSpec = `version: 1
services:
  api:
    type: container
    watch:
      - services/api/**
      - packages/shared/**
      - "!**/*.md"
    build:
      context: .
      dockerfile: services/api/Dockerfile
      args:
        NODE_ENV: production
    run:
      port: 8000
      health: { http: /healthz, timeout: 60s }
      resources: { cpu: 0.5, memory: 512Mi }
      secrets: [DATABASE_URL]
  worker:
    type: container
    watch:
      - services/worker/**
      - packages/shared/**
    build:
      dockerfile: services/worker/Dockerfile
    run:
      port: 9000
      health: { tcp: true }
  web:
    type: static
    watch: [apps/web/**, packages/ui/**]
    build:
      image: node:22
      command: pnpm i --frozen-lockfile && pnpm --filter web build
      output: apps/web/dist
`
