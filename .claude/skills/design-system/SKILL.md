---
name: design-system
description: "Apply Orbit v3 when building or reviewing shared web UI, sites, documentation or SwiftUI surfaces."
---

# Apply Orbit

Read [Foundations](https://design.m7kni.io/FOUNDATIONS.md) before changing a screen.
Use the [agent index](https://design.m7kni.io/llms.txt) for the appropriate pattern and the
[summary](https://design.m7kni.io/DESIGN.md) for generated values. Check the consumer's installed
version. Follow the [upgrade instructions](https://design.m7kni.io/docs/adoption.md) if needed.

## Build the screen

1. Find the product's real routes, working set, actions and vocabulary. Keep those decisions
   in the app. Check the [voice guide](https://design.m7kni.io/docs/voice.md). Keep personal
   introductions, portraits and writing intact.
2. Choose the layout. Eclipse gives consoles visible section links, saved views and search.
   Use one heading with a full-width list, a stable record or a narrow settings form. Public
   sites and docs use horizontal navigation. Studio opens with the author and a portrait.
3. Use `@m7kni/ui` or the [registry](https://design.m7kni.io/r/registry.json). Use full item
   URLs for shadcn. Use the theme once. Static sites need only CSS, fonts and marks. Native
   apps keep platform controls with Swift tokens.
4. Use semantic tokens for every UI colour. Pair Deep teal navigation with mint selection.
   Use Marigold for the main action. Use the teal accent for links on the workspace.
   Keep focus and text legible over every backing. Use Space Grotesk, tabular digits,
   Compact rows, Soft corners and Phosphor duotone. Use bold directional symbols.
5. Use `StatusWord` with a label and a reason. Keep stale evidence distinct from the last
   verdict. Pair counts and units. Give unavailable values a distinct representation.
   Use `NativeSelect` for ordinary text choices and `Select` for rich items. Name every control.
6. Offer recovery in place. Give destructive actions a scoped confirmation. Start focus on
   Cancel and restore it after dismissal.

## Verify

Check the installed build in both themes with the same synthetic fixtures. Try a wide and
narrow pane, zoom, keyboard navigation, selection across filters, returning from a record,
first load, refresh, empty results and errors. Check text and control contrast on hover,
focus and selection. Glide lasts 160 ms. Reduced motion switches instantly.

Exercise shared interfaces in two contexts. Run the consumer gate and, for shared changes,
`just check` in the design system. Keep product mock-ups in the product repository.
