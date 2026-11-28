package web

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed all:assets
var assetsFS embed.FS

func StaticHandler() http.Handler {
	sub, err := fs.Sub(assetsFS, "assets")
	if err != nil {
		panic(err)
	}
	fileServer := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		fileServer.ServeHTTP(w, r)
	})
}

func IndexHTML() ([]byte, error) {
	return assetsFS.ReadFile("assets/index.html")
}

func FaviconICO() ([]byte, error) {
	return assetsFS.ReadFile("assets/favicon.ico")
}
