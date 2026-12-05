//go:build !linux || xpack || enterprise

package server

import "context"

func startFleetMonitor(context.Context){}
