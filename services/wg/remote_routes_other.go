//go:build !linux

package wg

import "github.com/VaalaCat/frp-panel/defs"

func syncRemoteRoutes(*defs.WireGuardConfig) error { return nil }
