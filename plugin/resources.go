package main

import (
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

//go:embed all:static
var assets embed.FS

func resourceRoutes() ([]route, error) {
	var entries []route
	err := fs.WalkDir(assets, "static", func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		item := route{Path: strings.TrimPrefix(file, "static")}
		if item.Path == "/index.html" {
			item.Menu = pluginName
			item.Description = pluginDescription
		}
		entries = append(entries, item)
		return nil
	})
	return entries, err
}

func resource(name string) managementResponse {
	if !fs.ValidPath(name) || strings.ContainsAny(name, "\\%") {
		return problem(404, "资源不存在")
	}
	body, err := assets.ReadFile("static/" + name)
	if err != nil {
		return problem(404, "资源不存在")
	}
	contentType := mime.TypeByExtension(path.Ext(name))
	switch path.Ext(name) {
	case ".js", ".mjs":
		contentType = "text/javascript; charset=utf-8"
	case ".css":
		contentType = "text/css; charset=utf-8"
	case ".jpg", ".jpeg":
		contentType = "image/jpeg"
	case ".html":
		contentType = "text/html; charset=utf-8"
	}
	headers := http.Header{
		"Content-Type": {contentType}, "Cache-Control": {"no-cache"},
		"X-Content-Type-Options": {"nosniff"}, "Referrer-Policy": {"no-referrer"},
	}
	if name == "index.html" {
		headers.Set("Cache-Control", "no-store")
		headers.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'self'; frame-ancestors 'self'; base-uri 'none'; form-action 'none'")
	}
	return managementResponse{StatusCode: 200, Headers: headers, Body: body}
}
