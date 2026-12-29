package aiconnection

import (
	"context"
	"errors"
	"net"
	"slices"
	"testing"
)

func addresses(v ...string) (out []net.IPAddr) {
	for _, s := range v {
		out = append(out, net.IPAddr{IP: net.ParseIP(s)})
	}
	return out
}

func TestTailscaleCountsAsLocal(t *testing.T) {
	for ip, want := range map[string]bool{
		"100.64.0.1": true, "100.127.255.254": true, "::ffff:100.101.102.103": true, "fd7a:115c:a1e0::1": true,
		"192.168.1.4": true, "127.0.0.1": true,
		"100.63.255.255": false, "100.128.0.1": false, "8.8.8.8": false, "2606:4700::1": false,
	} {
		if got := LocalIP(net.ParseIP(ip)); got != want {
			t.Errorf("LocalIP(%s) = %v", ip, got)
		}
	}
	for _, ip := range []string{"100.100.100.200", "fd00:ec2::254", "169.254.169.254", "0.0.0.0", "224.0.0.1", "fe80::1"} {
		if checkIP(net.ParseIP(ip), true) == nil || checkIP(net.ParseIP(ip), false) == nil {
			t.Errorf("%s must never be dialed", ip)
		}
	}
}

func TestDialTriesEveryCheckedAddress(t *testing.T) {
	var tried []string
	dial := func(_ context.Context, _, address string) (net.Conn, error) {
		tried = append(tried, address)
		if address == "192.168.1.4:11434" {
			a, b := net.Pipe()
			_ = b.Close()
			return a, nil
		}
		return nil, errors.New("refused")
	}
	conn, err := dialChecked(t.Context(), "tcp", "11434", addresses("fd12::4", "192.168.1.4", "192.168.1.5"), true, dial)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if !slices.Equal(tried, []string{"[fd12::4]:11434", "192.168.1.4:11434"}) {
		t.Fatal(tried)
	}
	// One bad address condemns the name, wherever it stands in the answer.
	tried = nil
	if _, err = dialChecked(t.Context(), "tcp", "11434", addresses("192.168.1.4", "8.8.8.8"), true, dial); err == nil || len(tried) != 0 {
		t.Fatal("dialed before every address was checked", tried, err)
	}
	if _, err = dialChecked(t.Context(), "tcp", "1", addresses("192.168.1.5"), true, dial); err == nil {
		t.Fatal("a refused connection must be reported")
	}
}
