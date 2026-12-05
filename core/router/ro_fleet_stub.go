//go:build !linux || xpack || enterprise

package router

func fleetGroups() []CommonRouter { return nil }
