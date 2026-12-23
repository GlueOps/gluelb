package agent

import (
	"fmt"
	"net"
	"net/netip"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// Pods answer to the visitor's IP. These rules hand those replies back to our sockets instead of routing them out.
// The "iif lo" rule only matches the kernel's reverse-path check, which must still find the pod in the main table.
// The preferences are below 1024 so that they win over rules some CNIs add per pod (AWS VPC CNI uses 1536).
const (
	mark     = "0x10/0x10"
	table    = "30100"
	nftTable = `table ip gluelb { chain prerouting { type filter hook prerouting priority mangle; meta l4proto tcp socket transparent 1 meta mark set meta mark or 0x10; }; }`
)

var ipRules = [][]string{
	{"pref", "900", "iif", "lo", "fwmark", mark, "lookup", "main"},
	{"pref", "901", "fwmark", mark, "lookup", table},
}

func run(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// ensureNetwork adds whatever is missing. It runs regularly, because restarting systemd-networkd (which a systemd
// update does) deletes rules it does not know, and reloading a firewall can flush the nftables table.
func ensureNetwork() (repaired bool, err error) {
	for _, r := range ipRules {
		out, err := run("ip", "-4", "rule", "show", "pref", r[1])
		if err != nil {
			return repaired, err
		}
		if strings.Contains(out, "fwmark "+mark) {
			continue
		}
		repaired = true
		if _, err := run("ip", append([]string{"-4", "rule", "add"}, r...)...); err != nil {
			return repaired, err
		}
	}
	if _, err := run("ip", "-4", "route", "replace", "local", "0.0.0.0/0", "dev", "lo", "table", table); err != nil {
		return repaired, err
	}
	if out, err := run("nft", "list", "table", "ip", "gluelb"); err != nil || !strings.Contains(out, "socket transparent") {
		repaired = true
		if _, err := run("nft", nftTable); err != nil {
			return repaired, err
		}
	}
	return repaired, nil
}

func teardownNetwork() {
	for _, r := range ipRules {
		for {
			if _, err := run("ip", append([]string{"-4", "rule", "del"}, r...)...); err != nil {
				break
			}
		}
	}
	run("ip", "-4", "route", "flush", "table", table)
	run("nft", "delete", "table", "ip", "gluelb")
}

// dialAs connects to a pod on this node using the visitor's address as the source.
func dialAs(src netip.Addr, pod string) (net.Conn, error) {
	d := net.Dialer{
		Timeout:   3 * time.Second,
		LocalAddr: &net.TCPAddr{IP: src.AsSlice()},
		Control: func(_, _ string, rc syscall.RawConn) error {
			var err error
			if cerr := rc.Control(func(fd uintptr) {
				err = syscall.SetsockoptInt(int(fd), syscall.SOL_IP, syscall.IP_TRANSPARENT, 1)
			}); cerr != nil {
				return cerr
			}
			return err
		},
	}
	return d.Dial("tcp4", pod)
}
