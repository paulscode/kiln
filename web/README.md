# Kiln dashboard

The single-page app that `kilnd` serves. Svelte 5, Vite, TypeScript; no UI or chart library.

```sh
npm ci
npm run dev        # http://localhost:5173, against the mock backend
npm run check      # svelte-check + tsc (mock and config)
npm run build      # emits dist/, which the daemon embeds
npm run preview    # serve dist/ with the mock backend
```

## Mock backend

`mock/` is a Vite plugin that serves the whole `/api/v1` contract, both event streams
included, from a ticking in-memory node. The sign-in password is `kiln`. Add a query to any
page URL to reset the node into a state: `?mock=idle|busy|empty|paused|lowdisk|guard`, plus
`&login=1` to sign in as well. `KILN_MOCK=<state>` picks the state at start-up.

To use a real daemon instead: `KILN_API=http://<server>:8371 npm run dev`.

## Layout

- `src/lib/api/types.ts` is the API contract, shared with the daemon. Change both together.
- `src/lib/app.svelte.ts` holds the session and the live picture of the node (one `/overview`
  fetch, then the `/events` stream).
- `src/lib/charts/` are the hand-built charts; `palette.ts` records how each colour set was
  validated. `src/lib/kiln/` is the kiln illustration.
- `src/routes/` has one file per screen.

## Screenshots

`scripts/screenshots.mjs` drives system Chrome against the preview server (see its header).
