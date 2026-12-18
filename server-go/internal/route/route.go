// Package route is the mux a track registers its routes on. The server's
// mux records each pattern as it is registered, so the inventory check
// compares the patterns exactly rather than probing sample paths.
package route

import "net/http"

// Mux is the registration half of *http.ServeMux.
type Mux interface {
	Handle(pattern string, handler http.Handler)
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}
