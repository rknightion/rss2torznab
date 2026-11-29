# Web interface

React, Vite and Tailwind v4 on a vendored copy of the m7kni design system. The build goes to
`internal/webui/dist` and is embedded in the binary.

## Design system

`vendor-design.mjs` copies the registry components the app uses, the tokens, fonts, mark, `DESIGN.md`
and the agent skill, and records the source commit and a hash for each file in
`design-system.lock.json`. Update with `just design-sync`; add a component by naming it in `ITEMS`.

Where the app departs from a pattern, and why:

- **Releases are newest first, not worst first.** The list is a feed. The state filter and the stat
  strip lead to the rows that need attention.
- **`ListPage` is not used, only its `StatStrip`.** The block is fixed to device columns.
  `src/parts/parts.tsx` follows the same anatomy.
- **The table container does not clip.** The vendored `Table` scrolls sideways, which makes it the
  sticky header's ancestor, so the header would scroll away. `DataTable` scrolls the outer region.
- **Fonts are the system's own files.** The npm fonts use other family names than the tokens.
- **Type is compact and the sidebar is fixed at 200px**, as the shell requires. Phones are cramped.

## Layout

- `src/components`, `src/lib/utils.ts`, `src/theme.css`, `src/tokens.css`, `src/fonts*`: vendored.
- `src/parts`: what the pages share. `src/pages`: one file a destination.
- `src/lib`: API client, hash routes, formatting, theme. Views keep their filters in the address.
