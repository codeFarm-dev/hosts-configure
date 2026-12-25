package web

import (
	"embed"
	"io/fs"
)

//go:embed static/*
var content embed.FS

// StaticFS returns the embedded static web assets rooted at static/.
func StaticFS() (fs.FS, error) {
	return fs.Sub(content, "static")
}
