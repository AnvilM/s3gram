# Frontend: agent guide

## Scope
The frontend is the management UI for the whole application, not an S3 client.
- It MUST NOT offer anything the S3 protocol does: listing or browsing objects, upload, download, delete, copy, presigned links, creating or deleting buckets.
- It does not call the S3 endpoint. It MAY read management data about S3 from the control routes (`/ctl/v1/s3`), such as per-bucket totals, availability and queues.
- Object keys and contents are not shown.

## Design
[design-system.en.md](design-system.en.md) is the single authority for all design and UI work. The whole design MUST follow it completely.
- Read it before any UI change; when code and the document disagree, the document wins.
- Global CSS is only `src/app/styles/{tokens,base}.css`: copies of the "Ready-made code" section. Change the document first, then the copies.
- Styles of a component or a page are written in its `<style scoped>`, never in a global file. They use tokens only ([Where styles live](design-system.en.md#111-where-styles-live)).
- Before finishing, check the change against "Definition of Done".

## Stack
Vue 3 (`<script setup>`, TypeScript), Vite, vue-router, TanStack Vue Query, ofetch, vue-i18n, VueUse, Lucide.
Use an existing library before writing your own solution.

## Architecture
Feature-Sliced Design, laid out as in [design-system.en.md](design-system.en.md#11-architecture).

## Rules
- Code and docs are in English. User-facing strings live only in `src/shared/i18n/` (Russian and English).
- API calls go through `src/shared/api/`. The source of truth for shapes is the Go code of the services.
- Configuration comes from `.env.dev` and `.env.prod` (uncommitted copies of `.env.example`); `docker-compose.dev.yml` and `docker-compose.prod.yml` in this directory read them at container start.
- Check: `npm run build` and `npm run lint:fsd`.