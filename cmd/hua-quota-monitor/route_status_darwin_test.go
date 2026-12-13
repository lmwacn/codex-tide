//go:build darwin && cgo

package main

import "testing"

func TestRouteStatus(t *testing.T) { runAppKitTest(t, "route_status") }
