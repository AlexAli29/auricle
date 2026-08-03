# Screenshots for the landing page

The page expects these, and collapses the slot with a note when one is absent
rather than showing a broken image:

| file | what it should show |
|---|---|
| `main.png` | The device view: artwork, battery rings for both buds and the case, the noise-control selector |
| `settings.png` | The settings card, including the Spatial Audio toggle |

Capture them from a real session. The device artwork is state-driven — case
open, one bud out, both worn are all different images — so a mock-up would
misrepresent what the app actually does.

On GNOME, `Super`+`Print` captures a single window. Crop to the window with no
desktop background, and keep both images the same width so the page's rhythm
holds.

## Once `main.png` exists

Add an `og:image` to `site/index.html` so shared links render a picture rather
than a text-only card:

```html
<meta property="og:image" content="https://alexali29.github.io/auricle/screenshots/main.png">
<meta name="twitter:card" content="summary_large_image">
```

It is left out until then on purpose: a tag pointing at a missing file makes
chat clients show a broken card, which looks worse than no image at all.
