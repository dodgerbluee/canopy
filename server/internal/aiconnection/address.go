package aiconnection

import (
	"context"
	"errors"
	"net"
	"time"
)

const dialTimeout = 10 * time.Second

var (
	// Tailscale and other carrier-grade NAT ranges. Tailscale's IPv6 range is
	// a unique local address, which IsPrivate already covers.
	sharedRange = net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)}
	// Cloud metadata services that sit inside otherwise private ranges.
	metadataIPs = []net.IP{net.ParseIP("100.100.100.200"), net.ParseIP("fd00:ec2::254")}
)

// LocalIP reports whether an address belongs to a home or private network:
// this machine, a LAN, or a Tailscale network.
func LocalIP(ip net.IP) bool {
	if v4 := ip.To4(); v4 != nil && sharedRange.Contains(v4) {
		return true
	}
	return ip.IsPrivate() || ip.IsLoopback()
}

func checkIP(ip net.IP, local bool) error {
	if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return errors.New("AI endpoint address is not allowed")
	}
	for _, m := range metadataIPs {
		if ip.Equal(m) {
			return errors.New("AI endpoint address is not allowed")
		}
	}
	if local && !LocalIP(ip) {
		return errors.New("Deployment-local AI endpoints must resolve to a private or loopback address")
	}
	return nil
}

// dialChecked refuses the whole name if any of its addresses is not allowed,
// then tries exactly those addresses in order. The name is never resolved
// again, so it cannot change between the check and the connection.
func dialChecked(ctx context.Context, network, port string, ips []net.IPAddr, local bool, dial func(context.Context, string, string) (net.Conn, error)) (net.Conn, error) {
	for _, ip := range ips {
		if err := checkIP(ip.IP, local); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	end, _ := ctx.Deadline()
	last := errors.New("AI endpoint has no address")
	for i, ip := range ips {
		// An unreachable address leaves time for the ones after it.
		each, stop := context.WithTimeout(ctx, time.Until(end)/time.Duration(len(ips)-i))
		conn, err := dial(each, network, net.JoinHostPort(ip.String(), port))
		stop()
		if err == nil {
			return conn, nil
		}
		last = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, last
}
