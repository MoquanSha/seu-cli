package networkportal

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

type CampusRoute struct {
	Interface string
	Source    netip.Addr
}

func CurrentCampusRoute(ctx context.Context) (CampusRoute, error) {
	ip, err := localIPv4(ctx)
	if err != nil {
		return CampusRoute{}, err
	}
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is4() {
		return CampusRoute{}, errors.New("could not identify the campus route's IPv4 address")
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return CampusRoute{}, errors.New("could not read local network interfaces")
	}
	var found string
	for _, iface := range interfaces {
		if ownsAddress(iface, addr) {
			if found != "" {
				return CampusRoute{}, errors.New("campus route is ambiguous; specify --interface")
			}
			found = iface.Name
		}
	}
	if found == "" {
		return CampusRoute{}, errors.New("could not identify the campus route's interface; specify --interface")
	}
	return CampusRoute{Interface: found, Source: addr}, nil
}

func NewForInterface(ctx context.Context, name string) (Client, CampusRoute, error) {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return Client{}, CampusRoute{}, errors.New("network interface not found; use its exact OS name")
	}
	if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
		return Client{}, CampusRoute{}, errors.New("selected interface must be up and non-loopback")
	}
	probe := net.Dialer{Timeout: 5 * time.Second, ControlContext: func(ctx context.Context, network, address string, conn syscall.RawConn) error {
		return controlIPv4Interface(conn, iface)
	}}
	conn, err := probe.DialContext(ctx, "udp4", "w.seu.edu.cn:804")
	if err != nil {
		return Client{}, CampusRoute{}, errors.New("could not select an IPv4 route to the campus portal")
	}
	local := conn.LocalAddr().(*net.UDPAddr).IP
	_ = conn.Close()
	ip, ok := netip.AddrFromSlice(local)
	if !ok || !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsLinkLocalUnicast() || !ownsAddress(*iface, ip) {
		return Client{}, CampusRoute{}, errors.New("selected interface has no usable source IPv4 address for the campus route")
	}
	control := func(ctx context.Context, network, address string, conn syscall.RawConn) error {
		return controlIPv4Interface(conn, iface)
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second, LocalAddr: &net.TCPAddr{IP: ip.AsSlice()}, ControlContext: control}
	client := newClient(func(ctx context.Context, network, address string) (net.Conn, error) {
		return dialer.DialContext(ctx, "tcp4", address)
	}, func(context.Context) (string, error) { return ip.String(), nil }, iface.HardwareAddr.String())
	return client, CampusRoute{Interface: name, Source: ip}, nil
}

func localIPv4(ctx context.Context) (string, error) {
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(ctx, "udp4", "w.seu.edu.cn:804")
	if err != nil {
		return "", errors.New("could not select an IPv4 route to the campus portal")
	}
	ip := conn.LocalAddr().(*net.UDPAddr).IP.String()
	_ = conn.Close()
	return ip, nil
}

func ownsAddress(iface net.Interface, ip netip.Addr) bool {
	addrs, err := iface.Addrs()
	if err != nil {
		return false
	}
	for _, raw := range addrs {
		prefix, err := netip.ParsePrefix(raw.String())
		if err == nil && prefix.Addr().Unmap() == ip.Unmap() {
			return true
		}
	}
	return false
}

func (c Client) CampusOnline(ctx context.Context) (bool, error) {
	if c.hardwareAddr == "" {
		return false, errors.New("gateway status requires a selected network interface with a MAC address")
	}
	ip, err := c.sourceIPv4(ctx)
	if err != nil {
		return false, err
	}
	local, err := netip.ParseAddr(ip)
	if err != nil || !local.Is4() {
		return false, errors.New("could not identify the gateway status source IPv4")
	}
	fields := url.Values{"wlan_user_ip": {base64.StdEncoding.EncodeToString([]byte(ip))}, "wlan_user_mac": {strings.ReplaceAll(c.hardwareAddr, ":", "")}, "login_method": {"1"}}
	reply, err := c.request(ctx, "online_list", fields)
	if err != nil {
		return false, err
	}
	switch strings.TrimSpace(fmt.Sprint(reply["result"])) {
	case "0":
		return false, nil
	case "1":
		entries, ok := reply["list"].([]any)
		if !ok {
			return false, errors.New("unrecognized campus gateway status")
		}
		for _, raw := range entries {
			row, ok := raw.(map[string]any)
			if !ok {
				return false, errors.New("unrecognized campus gateway online entry")
			}
			addr, e := netip.ParseAddr(fmt.Sprint(row["online_ip"]))
			if e != nil {
				return false, errors.New("unrecognized campus gateway online entry")
			}
			if addr == local {
				return true, nil
			}
		}
		return false, nil
	default:
		return false, errors.New("unrecognized campus gateway status")
	}
}
