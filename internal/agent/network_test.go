package agent

import (
	"os"
	"strings"
	"testing"
)

// Needs its own network namespace with NET_ADMIN, ip and nft: see AGENTS.md.
func TestNetworkRulesAreRestored(t *testing.T) {
	if os.Getenv("NET_TEST") == "" {
		t.Skip("set NET_TEST=1 in a container with NET_ADMIN")
	}
	defer teardownNetwork()
	if repaired, err := ensureNetwork(); err != nil || !repaired {
		t.Fatal(repaired, err)
	}
	if repaired, err := ensureNetwork(); err != nil || repaired {
		t.Fatal("second pass should change nothing", repaired, err)
	}
	for name, brk := range map[string][]string{
		"networkd restart": {"ip", "-4", "rule", "del", "pref", "901"},
		"firewall reload":  {"nft", "flush", "ruleset"},
		"emptied table":    {"nft", "flush", "table", "ip", "gluelb"},
	} {
		if _, err := run(brk[0], brk[1:]...); err != nil {
			t.Fatal(err)
		}
		if repaired, err := ensureNetwork(); err != nil || !repaired {
			t.Error(name, repaired, err)
		}
	}
	teardownNetwork()
	out, _ := run("ip", "-4", "rule", "show")
	nft, _ := run("nft", "list", "tables")
	if strings.Contains(out, "0x10") || strings.Contains(nft, "gluelb") {
		t.Error("left behind:", out, nft)
	}
}
