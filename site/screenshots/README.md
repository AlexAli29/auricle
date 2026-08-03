# Screenshots for the landing page

Save the images with exactly these names in this directory. Each empty slot on
the page prints its own filename, so it is obvious which is missing when you
look at the rendered site.

| file | which screenshot |
|---|---|
| `main.png` | Both buds in ear, full window — artwork, three rings at 100/54/100, the noise selector. This is the hero image. |
| `battery.png` | One bud out: 79% with the charging bolt, case 65%, other bud 100%, and the "One bud out" pill. It carries the battery *and* ear-detection story at once. |
| `spatial.png` | The window scrolled to the full settings card, showing the Spatial Audio toggle and Tone Volume. |
| `preferences.png` | The Preferences dialog — behaviour, notifications and system options. |
| `connect.png` | Paired but not connected, with the Connect button. Shown in the install section. |

PNG, and keep the window shadow — the page adds a border and its own shadow, so
shots cropped tight to the window edge look best.

## After adding `main.png`

Add an `og:image` to `site/index.html` so shared links render a picture rather
than a text-only card:

```html
<meta property="og:image" content="https://alexali29.github.io/auricle/screenshots/main.png">
<meta name="twitter:card" content="summary_large_image">
```

It is left out until then on purpose: a tag pointing at a missing file makes
chat clients show a broken card, which looks worse than no image at all.

## Why these are not generated

The device artwork is state-driven — case open, one bud out, both worn are
different renders — so screenshots have to come from a real session to be
honest. GNOME also refuses programmatic screenshots to unsandboxed callers
(`org.gnome.Shell.Screenshot` returns `AccessDenied`), so they cannot be
captured by a script here.
