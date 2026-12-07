//go:build !linux || xpack || enterprise

package server

import ("context";"net/http")

func startFleetMonitor(context.Context){}

func wrapFleetNativeMaintenance(h http.Handler)http.Handler{return h}
