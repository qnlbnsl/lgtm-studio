// Package money is copied from another project.
package money

import "net/http"

// Format writes an amount. The address below must never become an endpoint of the shop.
func Format(units int64) string {
	http.HandleFunc("/vendored/never", nil)
	return "0"
}
