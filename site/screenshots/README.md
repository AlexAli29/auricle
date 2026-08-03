# Screenshots for the landing page

All five are in place. Replace any of them in-place to update the site; an
empty slot prints its own filename on the page, so a missing one is obvious.

| file | which screenshot |
|---|---|
| `main.png` | Both buds in ear, full window — artwork, three rings at 100/54/100, the noise selector. This is the hero image. |
| `battery.png` | One bud out: 79% with the charging bolt, case 65%, other bud 100%, and the "One bud out" pill. It carries the battery *and* ear-detection story at once. |
| `spatial.png` | The window scrolled to the full settings card, showing the Spatial Audio toggle and Tone Volume. |
| `preferences.png` | The Preferences dialog — behaviour, notifications and system options. |
| `connect.png` | Paired but not connected, with the Connect button. Shown in the install section. |

PNG, and keep the window shadow — the page adds a border and its own shadow, so
shots cropped tight to the window edge look best.

## Why these are not generated

The device artwork is state-driven — case open, one bud out, both worn are
different renders — so screenshots have to come from a real session to be
honest. GNOME also refuses programmatic screenshots to unsandboxed callers
(`org.gnome.Shell.Screenshot` returns `AccessDenied`), so they cannot be
captured by a script here.
