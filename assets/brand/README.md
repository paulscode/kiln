# Kiln brand assets

A kiln is where you fire what you've built. The icon shows exactly that: a brick kiln mouth, and inside it a
glowing cube made of three layers (a package, an image, a build) being fired.

![Contact sheet](contact-sheet.png)

## Files

| File | What it is for |
| --- | --- |
| [`../../icon.svg`](../../icon.svg) | **The StartOS package icon.** Written by `render.sh` from `icon-master.svg`; do not edit it by hand. |
| `icon-master.svg` | The editable master of the icon, commented and indented. Edit this one. |
| `favicon.svg` | The icon redrawn for 16–32 px: thicker arch, bigger cube, no brick joints or sparks. Use it for browser tabs. |
| `mark.svg` | The glyph alone (arch and cube) on a transparent background, in flat colours that hold on both dark and light. For the dashboard header and anywhere the tile would be too heavy. |
| `mark-mono.svg` | The same glyph in one colour. It paints with `currentColor`, so it takes the text colour when inlined. |
| `wordmark.svg` | Mark plus the word "Kiln" in cream, for dark backgrounds. |
| `wordmark-on-light.svg` | The same with charcoal lettering and deeper cube colours, for light backgrounds. |
| `social-preview.svg` | 1280×640 card: icon, name and "Native multi-arch builds on your StartOS server". |
| `icon-512.png`, `icon-192.png` | PNG exports of `icon.svg` (transparent corners). |
| `logo.png` | `icon.svg` at 480×480, for a README header. |
| `social-preview.png` | PNG of the card, for GitHub's repository social preview setting. |
| `contact-sheet.html`, `contact-sheet.png` | Review sheet: every asset at every size on charcoal and on white. |
| `render.sh` | Rebuilds `icon.svg` and every PNG from the SVG masters. |

Every SVG is self-contained: no raster images, no scripts, no external references, no fonts. The lettering of
"Kiln" was drawn for this mark and is not a typeface; its `n` is a plain arch on purpose, repeating the kiln
mouth, and the dot of the `i` is an ember. The tagline on the social card is Inter Medium (SIL Open Font
License 1.1) converted to outlines.

Element ids are prefixed per file (`kiln-` in the icon, `kf-` in the favicon, `ks-` in the card), so the SVGs
can be inlined into one HTML page without their gradients colliding.

## Palette

| Role | Colours |
| --- | --- |
| Ember (the one accent; hotter is lighter) | `#FFB347` `#FF8C2B` `#F9601A` `#E04A12` `#B6340E` |
| White-hot highlights | `#FFF9E8` `#FFE9B0` |
| Clay (brick, quiet secondary) | `#C4673F`, drawn in the icon as `#F2A878` → `#B2552E` |
| Charcoal (surfaces) | `#141110` `#1B1716` `#241E1C`; the icon tile runs `#302621` → `#18120F` |
| Cream (text on charcoal) | `#F5EDE6` |

The cube's three faces are always top lightest, left mid, right deepest: `#FFE9B0` / `#FFB347` / `#F9601A` on
dark (`wordmark.svg`), `#FFC15A` / `#FF8C2B` / `#E04A12` on light (`wordmark-on-light.svg`), and the in-between
`#FFCF70` / `#FF9A2E` / `#E8521A` in `mark.svg`, which has to work on either.

## Using them

- **Clear space.** Keep at least one eighth of the tile's width free around the icon, and at least half the
  height of the letter K free around the wordmark and the mark.
- **Minimum sizes.** `icon.svg` 32 px; below that switch to `favicon.svg`, which holds to 16 px. `mark.svg`
  20 px. Wordmarks 24 px tall.
- **Backgrounds.** The icon carries its own tile and works on anything. Use `wordmark.svg` on charcoal and
  `wordmark-on-light.svg` on white or cream; in a README, a `<picture>` element with a
  `prefers-color-scheme` source switches between the two.
- **Circle crops.** Some StartOS views crop package icons to a circle. The crown of the arch and the cube sit
  inside the inscribed circle, so the icon survives it; only the tile corners and the feet of the arch are
  trimmed.
- **Don't** recolour the cube with cool colours, rotate or outline the tile, or redraw the lettering in a font.

## Regenerating

Edit `icon-master.svg` (or any other SVG here), then run:

```sh
assets/brand/render.sh                 # needs Google Chrome; CHROME=chromium to use another binary
```

It rewrites `icon.svg` (the master with comments and indentation stripped, checked against StartOS's 40 KiB
limit for package icons) and redraws the PNGs. Each PNG is one headless-Chrome screenshot whose window size
is the output size, for example:

```sh
google-chrome --headless=new --disable-gpu --hide-scrollbars --force-device-scale-factor=1 \
  --default-background-color=00000000 --window-size=512,512 \
  --screenshot=assets/brand/icon-512.png "file://$PWD/icon.svg"
```

Use a browser-grade renderer for any other size or format. ImageMagick's built-in SVG reader drops the
gradients and clip paths and draws an almost empty tile; the icon was checked in Chrome and Firefox, which
agree to within anti-aliasing.
