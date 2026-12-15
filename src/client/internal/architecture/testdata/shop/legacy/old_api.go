// Package legacy held the first web addresses of the shop.
//
// Deprecated: the package api answers every address now.
package legacy

import "net/http"

// Routes registered the old addresses.
func Routes(mux *http.ServeMux) {
	mux.HandleFunc("/v0/orders", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusGone)
	})
}
