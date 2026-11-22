// Package web serves the embedded single-page application.
//
// The Go module lives in backend/ while the frontend builds to frontend/dist,
// so the SPA is embedded from internal/web/dist. A committed placeholder
// index.html keeps `go build` working without a frontend build; the Docker
// build (and `make build`) replace the directory contents with the real
// frontend/dist before compiling. Everything in dist except the placeholder
// is git-ignored.
package web
