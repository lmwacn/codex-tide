//go:build darwin && cgo

package main

import "testing"

func TestRouteWindow(t *testing.T) { runAppKitTest(t, "route_window") }
