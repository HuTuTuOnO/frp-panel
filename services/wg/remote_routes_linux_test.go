//go:build linux

package wg

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/VaalaCat/frp-panel/defs"
	"github.com/VaalaCat/frp-panel/pb"
	"github.com/stretchr/testify/require"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

func TestRemoteRouteProtocol(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "rt_protos.d")
	require.NoError(t, ensureRemoteRouteProtocol(dir))
	require.NoError(t, ensureRemoteRouteProtocol(dir))
	path := filepath.Join(dir, "frppanel.conf")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "242 frppanel\n", string(data))
	require.NoError(t, os.WriteFile(path, []byte("242 other\n"), 0644))
	require.Error(t, ensureRemoteRouteProtocol(dir))
	data, err = os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "242 other\n", string(data))
}

func TestRemoteRoutes(t *testing.T) {
	cfg := &defs.WireGuardConfig{WireGuardConfig: &pb.WireGuardConfig{
		LocalAddress: "10.0.99.2/24", AdvertisedRoutes: []string{"192.168.88.0/24"},
		Peers: []*pb.WireGuardPeerConfig{{AllowedIps: []string{"10.0.99.1/32", "192.168.88.1/32", "0.0.0.0/0", "2001:db8::/64", "192.168.9.0/24", "203.0.113.5/32"}}},
	}}
	got, err := remoteRoutes(cfg)
	require.NoError(t, err)
	require.Equal(t, map[netip.Prefix]struct{}{netip.MustParsePrefix("192.168.9.0/24"): {}, netip.MustParsePrefix("203.0.113.5/32"): {}}, got)
}

func TestSyncRemoteRoutes(t *testing.T) {
	requireKernelWG(t)
	link := &netlink.Dummy{LinkAttrs: netlink.LinkAttrs{Name: "frpp-rt-test"}}
	require.NoError(t, netlink.LinkAdd(link))
	t.Cleanup(func() { require.NoError(t, netlink.LinkDel(link)) })
	require.NoError(t, netlink.LinkSetUp(link))
	cfg := &defs.WireGuardConfig{WireGuardConfig: &pb.WireGuardConfig{InterfaceName: link.Name, LocalAddress: "10.0.99.2/24", Peers: []*pb.WireGuardPeerConfig{{AllowedIps: []string{"192.0.2.0/24", "198.51.100.0/24"}}}}}
	dst, err := netlink.ParseIPNet("198.51.100.0/24")
	require.NoError(t, err)
	require.NoError(t, netlink.RouteAdd(&netlink.Route{LinkIndex: link.Index, Dst: dst, Protocol: unix.RTPROT_STATIC, Scope: netlink.SCOPE_LINK}))
	require.NoError(t, syncRemoteRoutes(cfg))
	require.NoError(t, syncRemoteRoutes(cfg))
	routes, err := netlink.RouteList(link, netlink.FAMILY_V4)
	require.NoError(t, err)
	require.Len(t, routes, 2)
	for _, route := range routes {
		if route.Dst.String() == "192.0.2.0/24" {
			require.Equal(t, netlink.RouteProtocol(remoteRouteProtocol), route.Protocol)
		}
	}
	cfg.Peers = nil
	require.NoError(t, syncRemoteRoutes(cfg))
	routes, err = netlink.RouteList(link, netlink.FAMILY_V4)
	require.NoError(t, err)
	require.Len(t, routes, 1)
	require.Equal(t, "198.51.100.0/24", routes[0].Dst.String())
	require.Equal(t, netlink.RouteProtocol(unix.RTPROT_STATIC), routes[0].Protocol)
}
