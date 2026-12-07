//go:build !linux || xpack || enterprise

package server
import "net/http"
func wrapNativeMaintenance(h http.Handler)http.Handler{return h}
