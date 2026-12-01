// Package ui holds the front end every Burrow app shares: the theme tokens
// and base styles (css/), and the ES modules for the title bar, the hash
// router, the widgets and the editable reference tables (js/). README.md in
// this directory documents them.
//
// An app serves these files under _ui/ beside its own:
//
//	static := web.Mount(appFS, map[string]fs.FS{"_ui": ui.FS})
//	mux.Handle("/", web.Static(static, false))
//
// so its pages link to "_ui/css/base.css" and import "../_ui/js/shell.js",
// relative like everything else an app serves. The files are pinned with the
// module version in the app's go.mod: an app looks the way it was tested.
package ui

import (
	"embed"
	"io/fs"
)

//go:embed css js
var files embed.FS

// FS has css/... and js/... at its root.
var FS fs.FS = files
