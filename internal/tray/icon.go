package tray

import _ "embed"

// iconPNG is the tray icon: a light glyph with a faint dark outline so it
// reads on both dark and light panels.
//
//go:embed icon.png
var iconPNG []byte
