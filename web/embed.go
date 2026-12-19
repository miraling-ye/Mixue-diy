package web

import _ "embed"

//go:embed index.html
var IndexHTML []byte

//go:embed editor.js
var EditorJS []byte
