//go:build linux

package wg

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"github.com/VaalaCat/frp-panel/defs"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// 使用独立的路由协议号识别 Agent 安装的路由，避免撤销管理员手工添加的路由。
const remoteRouteProtocol = 242

// iproute2 通过 rt_protos.d 显示和解析协议名，内核始终使用数值。
func ensureRemoteRouteProtocol(dir string) error {
	path := filepath.Join(dir, "frppanel.conf")
	data := fmt.Sprintf("%d frppanel\n", remoteRouteProtocol)
	contents, err := os.ReadFile(path)
	if err == nil {
		if strings.TrimSpace(string(contents)) != strings.TrimSpace(data) {
			return fmt.Errorf("unexpected protocol mapping in %s, expected %q", path, strings.TrimSpace(data))
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	// 写完整后再发布；多个接口并发启动时避免覆盖现有文件。
	file, err := os.CreateTemp(dir, ".frppanel-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.WriteString(data)
	if err == nil {
		err = file.Chmod(0644)
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err := os.Link(file.Name(), path); errors.Is(err, os.ErrExist) {
		contents, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(contents)) == strings.TrimSpace(data) {
			return nil
		}
		return fmt.Errorf("conflicting protocol mapping in %s", path)
	} else {
		return err
	}
}

func remoteRoutes(ifce *defs.WireGuardConfig) (map[netip.Prefix]struct{}, error) {
	local, err := netip.ParsePrefix(ifce.GetLocalAddress())
	if err != nil {
		return nil, fmt.Errorf("parse local address: %w", err)
	}
	excluded := []netip.Prefix{local}
	for _, raw := range ifce.GetAdvertisedRoutes() {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			return nil, fmt.Errorf("parse advertised route %q: %w", raw, err)
		}
		excluded = append(excluded, prefix)
	}
	desiredRoutes := make(map[netip.Prefix]struct{})
	for _, peer := range ifce.GetPeers() {
	nextPrefix:
		for _, raw := range peer.GetAllowedIps() {
			prefix, err := netip.ParsePrefix(raw)
			if err != nil {
				return nil, fmt.Errorf("parse allowed ip %q: %w", raw, err)
			}
			if !prefix.Addr().Is4() || prefix.Bits() == 0 {
				continue
			}
			for _, local := range excluded {
				if local.Overlaps(prefix) {
					continue nextPrefix
				}
			}
			desiredRoutes[prefix.Masked()] = struct{}{}
		}
	}
	return desiredRoutes, nil
}

// syncRemoteRoutes 在接口锁内调用，在主路由表中按前缀检查，已有路由优先。
func syncRemoteRoutes(ifce *defs.WireGuardConfig) error {
	desiredRoutes, err := remoteRoutes(ifce)
	if err != nil {
		return err
	}
	link, err := netlink.LinkByName(ifce.GetInterfaceName())
	if err != nil {
		return fmt.Errorf("lookup route interface: %w", err)
	}
	routes, err := netlink.RouteListFiltered(netlink.FAMILY_V4, &netlink.Route{Table: unix.RT_TABLE_MAIN}, netlink.RT_FILTER_TABLE)
	if err != nil {
		return fmt.Errorf("list ipv4 routes: %w", err)
	}
	existing := make(map[netip.Prefix]bool, len(routes))
	var errs []error
	for _, route := range routes {
		if route.Dst == nil {
			continue
		}
		prefix, err := netip.ParsePrefix(route.Dst.String())
		if err != nil {
			return err
		}
		if _, ok := desiredRoutes[prefix]; ok {
			existing[prefix] = true
			continue
		}
		if route.LinkIndex != link.Attrs().Index || route.Protocol != remoteRouteProtocol || route.Table != unix.RT_TABLE_MAIN {
			continue
		}
		if err := netlink.RouteDel(&route); err != nil && !errors.Is(err, unix.ESRCH) {
			errs = append(errs, fmt.Errorf("delete remote route %s: %w", prefix, err))
		}
	}
	for prefix := range desiredRoutes {
		if existing[prefix] {
			continue
		}
		route := netlink.Route{
			LinkIndex: link.Attrs().Index, Table: unix.RT_TABLE_MAIN,
			Dst:   &net.IPNet{IP: net.IP(prefix.Addr().AsSlice()), Mask: net.CIDRMask(prefix.Bits(), 32)},
			Scope: netlink.SCOPE_LINK, Protocol: remoteRouteProtocol,
		}
		if err := netlink.RouteAdd(&route); err != nil && !errors.Is(err, unix.EEXIST) {
			errs = append(errs, fmt.Errorf("add remote route %s: %w", prefix, err))
		}
	}
	return errors.Join(errs...)
}
