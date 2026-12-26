package dashboard

import (
	"embed"
	"io/fs"
)

//go:embed static/*
var rawFS embed.FS

// FS returns the embedded static dashboard filesystem rooted at static/.
func FS() fs.FS {
	sub, err := fs.Sub(rawFS, "static")
	if err != nil {
		panic(err)
	}
	return sub
}
