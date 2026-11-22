// Package resources embeds the application's images.
package resources

import _ "embed"

// Icon is the 1024×1024 application icon.
//
//go:embed icon.png
var Icon []byte

// Tray is the 32×32 tray icon.
//
//go:embed tray.png
var Tray []byte

// DuckySheet is the 192×128 sprite sheet used by the mascot.
//
//go:embed ducky_3_spritesheet.png
var DuckySheet []byte
