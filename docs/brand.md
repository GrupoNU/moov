# The Muu brand

A cow's face made of black patches with a pink muzzle, and a word built from the
same shape. This page says which file to use, how, and what to leave alone.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/brand/lockup-dark.svg">
  <img src="assets/brand/lockup.svg" alt="Muu" width="280">
</picture>

## Not covered by the code license

Muu's code is [AGPL-3.0](../LICENSE). **The name and the logo are not licensed
with it.** You may use them to refer to this project: in an article, a list of
integrations, or a page saying your server runs Muu. You may not use them as the
name or the mark of your own product. If you distribute a fork, give it its own
name and its own icons.

Operators have nothing to change for that: a hostname can carry its own name,
logo and colours ([deploy guide](../deploy/README.md)), and Muu's mark then
disappears from it.

## Files

Everything is in [`assets/brand/`](assets/brand/), as SVG outlines with no fonts.

| File | Use |
|---|---|
| `lockup.svg`, `lockup-dark.svg` | Face and word on one line, for light and dark backgrounds. The default choice |
| `lockup-stacked.svg`, `lockup-stacked-dark.svg` | Face above word: the sign-in panel, square spaces |
| `symbol.svg` | The face alone, 48 px and up |
| `symbol-32.svg`, `symbol-16.svg` | The face redrawn for 24 to 47 px, and for 16 to 23 px |
| `symbol-black.svg`, `symbol-white.svg` | One colour: printing, engraving, mid-grey backgrounds |
| `icon-any.svg`, `icon-maskable.svg`, `icon-apple.svg` | Sources of the app icons |
| `favicon-32.svg`, `favicon-16.svg` | Sources of the browser tab icons |

The PNG files the product ships live twice, byte for byte the same (a test
checks it): `web/public/icons/` and `internal/jmaphttp/brandassets/icons/`. They
are exported by hand from the SVG sources above, at the size in each name. To
replace one, export it and copy it to both places. In the app the mark is inline
in `web/src/components/MuuLogo.tsx`, and a test compares it with these files.

## Clear space

Leave at least 20 units on every side, on the drawing's 256-unit grid: the width
of the white stripe between the patches.

## Minimum sizes

- Lockup: 70 px wide.
- Stacked lockup: 90 px tall.
- Face alone: 16 px, with `symbol-16.svg`. Never shrink `symbol.svg` below 48 px;
  the stripe turns grey.

## Colours

| Name | Value | Where |
|---|---|---|
| Ink | `#111418` | The patches, the word, and the interface's accent |
| Muzzle | `#EC6A88` | The muzzle, and nothing else |

The pink reads at 3:1 on white: enough for a shape, not for text. The interface
never uses it. On mid greys it fades, so use a one-colour version there. In the
app, the patches take the theme's strong text colour, which is a hair away from
the ink in the light theme and near-white in the dark one.

## Please do not

- add eyes, horns, a smile or an ear tag (one exception: inside the app, the
  empty inbox shows the face with its eyes closed, content; nowhere else);
- outline it, tilt it, stretch it, or recolour the patches;
- show the muzzle without the rest of the face: alone, it is a pig's;
- put it in a ring, or put an envelope in its mouth;
- set text or buttons in the pink.
