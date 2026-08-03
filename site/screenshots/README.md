# Screenshots for the landing page

The page expects these, and collapses the slot with a note when one is absent
rather than showing a broken image:

| file | what it should show |
|---|---|
| `main.png` | The whole window: artwork, three battery rings, the noise-control selector. This is the hero image. |
| `battery.png` | Close-up of the three rings, ideally with one bud charging so the bolt is visible |
| `noise.png` | The noise-control selector, cropped tight, with the glass thumb on one mode |
| `spatial.png` | The settings card with the Spatial Audio toggle switched on |
| `ear.png` | The device view with one bud out of the case, so the wear pill reads something other than "Both in ear" |

Each slot on the page names its own filename while empty, so it is obvious
which is which when you look at the site.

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
