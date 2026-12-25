package panel

import (
	"crypto/sha256"
	"darkls-panel/internal/routerenv"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type firewallRule []string

// Installation, health checks and manual diagnostics must agree on every LAN hook.
type lanChain struct {
	table, hook, top, a, b string
}

var (
	tcpChain   = lanChain{"nat", "PREROUTING", "DV_NAT", "DV_NA", "DV_NB"}
	udpChain   = lanChain{"mangle", "PREROUTING", "DV_UDP", "DV_UA", "DV_UB"}
	inputChain = lanChain{"filter", "INPUT", "DV_IN", "DV_IA", "DV_IB"}
	lanChains  = [...]lanChain{tcpChain, udpChain, inputChain}
)

func (v lanChain) hookArgs(op string) []string {
	args := []string{"-t", v.table, op, v.hook}
	if op == "-I" {
		args = append(args, "1")
	}
	return append(args, "-i", routerenv.LANInterface, "-s", routerenv.LANPrefix, "-j", v.top)
}

func (s *Server) checkHook(v lanChain) error {
	out, err := s.run("iptables", v.hookArgs("-C")...)
	if err == nil {
		return nil
	}
	if e := s.networkContext().Err(); e != nil {
		return e
	}
	// A busy xtables lock does not mean the hook was removed.
	var exit interface{ ExitCode() int }
	if (errors.As(err, &exit) && exit.ExitCode() == 4) || strings.Contains(string(out), "xtables lock") {
		return fmt.Errorf("%w: iptables занят (%s)", errDiagnosticIncomplete, v.top)
	}
	return fmt.Errorf("отсутствует подключение %s: %w", v.top, err)
}

func (s *Server) checkLANHooks() error {
	for _, v := range lanChains {
		if err := s.checkHook(v); err != nil {
			return err
		}
	}
	return nil
}

func groupSet(id string) string {
	h := sha256.Sum256([]byte(id))
	return "dv_g_" + hex.EncodeToString(h[:6])
}
func (g Group) active(now int64) bool {
	if g.EnabledUntil > 0 && now >= g.EnabledUntil {
		return g.TimedPrevious
	}
	return g.Enabled
}
func (g Group) quicBlocked(now int64) bool {
	if g.QUICUntil > 0 && now >= g.QUICUntil {
		return g.QUICPrevious
	}
	if g.BlockQUIC == nil {
		return g.ID == "youtube"
	}
	return *g.BlockQUIC
}
func boolRef(b bool) *bool { return &b }
func dnsConfigForState(st State) []byte {
	data := string(dnsConfig(activeDomains(st)))
	owners := map[string][]string{}
	for _, g := range st.Groups {
		if g.active(time.Now().Unix()) {
			for _, d := range g.Domains {
				owners[d] = append(owners[d], groupSet(g.ID))
			}
		}
	}
	lines := strings.Split(data, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "ipset=/") {
			f := strings.SplitN(l, "/", 3)
			if len(f) == 3 {
				sets := owners[f[1]]
				sort.Strings(sets)
				if len(sets) > 0 {
					lines[i] += "," + strings.Join(sets, ",")
				}
			}
		}
	}
	return []byte(strings.Join(lines, "\n"))
}
func (s *Server) groupRegistry() map[string]string {
	m := map[string]string{}
	if e := readJSON(s.runtimePath("group-registry.json"), &m); e != nil || m == nil {
		return map[string]string{}
	}
	return m
}
func (s *Server) ensureGroupSets(st State) error {
	reg := s.groupRegistry()
	for _, spec := range [][]string{{"create", "darkls_vpn", "hash:ip", "family", "inet", "timeout", "86400", "-exist"}, {"create", "darkls_yt", "hash:ip", "family", "inet", "timeout", "86400", "-exist"}, {"create", "darkls_tg", "hash:net", "family", "inet", "-exist"}} {
		if out, e := s.run("ipset", spec...); e != nil {
			return fmt.Errorf("IP-набор: %s", limited(out))
		}
	}
	for _, g := range st.Groups {
		name := groupSet(g.ID)
		if out, e := s.run("ipset", "create", name, "hash:ip", "family", "inet", "timeout", "86400", "-exist"); e != nil {
			return fmt.Errorf("IP-набор группы: %s", limited(out))
		}
		reg[g.ID] = name
	}
	return atomicWrite(s.runtimePath("group-registry.json"), jsonBytes(reg))
}

var privateRanges = []string{"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.168.0.0/16", "224.0.0.0/4", "240.0.0.0/4"}

func (s *Server) natListings() map[string]string {
	result := map[string]string{}
	for _, chain := range []string{tcpChain.top, tcpChain.a, tcpChain.b} {
		out, _ := s.run("iptables", "-t", "nat", "-S", chain)
		result[chain] = string(out)
	}
	return result
}

func exclusionsFrom(listings map[string]string) []string {
	found := map[string]bool{}
	for _, r := range privateRanges {
		found[r] = true
	}
	// Preserve existing endpoint exclusions, including after switching profiles.
	for _, out := range listings {
		for _, line := range strings.Split(out, "\n") {
			f := strings.Fields(line)
			if len(f) == 6 && f[2] == "-d" && f[4] == "-j" && f[5] == "RETURN" {
				if p, e := netip.ParsePrefix(f[3]); e == nil && p.Addr().Is4() {
					found[p.String()] = true
				}
			}
		}
	}
	// Router-originated tunnel sockets are not intercepted; an unresolved endpoint
	// is not a reason to interrupt working LAN connections.
	out := make([]string, 0, len(found))
	for p := range found {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
func buildPolicyRules(st State, reg map[string]string, excludes []string) (nat, udp, input []firewallRule) {
	now := time.Now().Unix()
	if st.Policy.Mode != "all" && st.Policy.Mode != "" {
		r := firewallRule{"-m", "set"}
		if st.Policy.Mode == "include" {
			r = append(r, "!")
		}
		r = append(r, "--match-set", "darkls_devices", "src", "-j", "RETURN")
		nat = append(nat, r)
		udp = append(udp, r)
	}
	nat = append(nat, firewallRule{"-p", "udp", "--dport", "53", "-j", "REDIRECT", "--to-ports", routerenv.DNSPort}, firewallRule{"-p", "tcp", "--dport", "53", "-j", "REDIRECT", "--to-ports", routerenv.DNSPort})
	udp = append(udp, firewallRule{"-p", "udp", "--dport", "53", "-j", "RETURN"})
	for _, p := range excludes {
		r := firewallRule{"-d", p, "-j", "RETURN"}
		nat = append(nat, r)
		udp = append(udp, r)
	}
	redirect := func(set string) {
		nat = append(nat, firewallRule{"-p", "tcp", "-m", "set", "--match-set", set, "dst", "-j", "REDIRECT", "--to-ports", routerenv.TCPPort})
		udp = append(udp, firewallRule{"-p", "udp", "-m", "set", "--match-set", set, "dst", "-j", "TPROXY", "--on-ip", "127.0.0.1", "--on-port", routerenv.UDPPort, "--tproxy-mark", routerenv.Mark})
	}
	active := map[string]bool{}
	for _, g := range st.Groups {
		if !g.active(now) {
			continue
		}
		active[g.ID] = true
		redirect(groupSet(g.ID))
		if g.ID == "telegram" {
			redirect("darkls_tg")
		}
		if g.quicBlocked(now) {
			input = append(input, firewallRule{"-p", "udp", "--dport", "443", "-m", "set", "--match-set", groupSet(g.ID), "dst", "-j", "REJECT", "--reject-with", "icmp-port-unreachable"})
			if g.ID == "youtube" {
				input = append(input, firewallRule{"-p", "udp", "--dport", "443", "-m", "set", "--match-set", "darkls_yt", "dst", "-j", "REJECT", "--reject-with", "icmp-port-unreachable"})
			}
		}
	}
	// Active groups win shared CDN addresses. Inactive/removed groups then bypass
	// the legacy union so a newly enabled timed group can actually expire.
	ids := []string{}
	for id := range reg {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if !active[id] {
			r := firewallRule{"-m", "set", "--match-set", reg[id], "dst", "-j", "RETURN"}
			nat = append(nat, r)
			udp = append(udp, r)
		}
	}
	redirect("darkls_vpn")
	input = append(input, firewallRule{"-p", "udp", "-m", "mark", "--mark", routerenv.Mark, "-j", "ACCEPT"}, firewallRule{"-p", "udp", "--dport", routerenv.DNSPort, "-j", "ACCEPT"}, firewallRule{"-p", "tcp", "-m", "multiport", "--dports", routerenv.AcceptedTCPPorts, "-j", "ACCEPT"})
	return
}

// Build an unreferenced body chain, then insert its jump before removing old
// rules. No global flush, no Xray restart and no empty live-chain interval.
func (s *Server) installBody(table, top, a, b string, rules []firewallRule) error {
	old, err := s.run("iptables", "-t", table, "-S", top)
	if err != nil {
		if out, e := s.run("iptables", "-t", table, "-N", top); e != nil {
			return fmt.Errorf("создание цепочки %s/%s: %s", table, top, limited(out))
		}
		old = nil
	}
	var previous []string
	for _, line := range strings.Split(string(old), "\n") {
		if rule, ok := strings.CutPrefix(line, "-A "+top+" "); ok {
			previous = append(previous, rule)
		}
	}
	candidate := a
	for _, rule := range previous {
		switch rule {
		case "-j " + a:
			candidate = b
		case "-j " + b:
			candidate = a
		default:
			continue
		}
		break
	}
	// A previous interrupted commit may have left the inactive body's jump.
	count := len(previous)
	for i := len(previous) - 1; i >= 0; i-- {
		if previous[i] == "-j "+candidate {
			if out, e := s.run("iptables", "-t", table, "-D", top, strconv.Itoa(i+1)); e != nil {
				return fmt.Errorf("отключение резервной цепочки %s/%s: %s", table, candidate, limited(out))
			}
			count--
		}
	}
	_, _ = s.run("iptables", "-t", table, "-N", candidate)
	if out, e := s.run("iptables", "-t", table, "-F", candidate); e != nil {
		return fmt.Errorf("подготовка правил: %s", limited(out))
	}
	for _, r := range rules {
		args := append([]string{"-t", table, "-A", candidate}, r...)
		if out, e := s.run("iptables", args...); e != nil {
			return fmt.Errorf("правило %s: %s", top, limited(out))
		}
	}
	if out, e := s.run("iptables", "-t", table, "-I", top, "1", "-j", candidate); e != nil {
		return fmt.Errorf("подключение правил: %s", limited(out))
	}
	// Any legacy gate or old jump belongs after the newly installed jump.
	for i := 0; i < count; i++ {
		if out, e := s.run("iptables", "-t", table, "-D", top, "2"); e != nil {
			return fmt.Errorf("удаление прежних правил %s/%s: %s", table, top, limited(out))
		}
	}
	return nil
}

type chainPolicy struct {
	lanChain
	rules []firewallRule
}

func policyChains(nat, udp, input []firewallRule) []chainPolicy {
	return []chainPolicy{{tcpChain, nat}, {udpChain, udp}, {inputChain, input}}
}

func (s *Server) syncGroupRouting() error {
	if s.disabled() {
		return nil
	}
	st, e := s.state()
	if e != nil {
		return e
	}
	if e = s.ensureGroupSets(st); e != nil {
		return e
	}
	return s.syncPreparedRouting(st)
}
func (s *Server) syncPreparedRouting(st State) error {
	var e error
	ips, digest, _ := s.devicePlan(st.Policy)
	if e = s.replaceDeviceSet(st.Policy, ips); e != nil {
		return e
	}
	if out, e := s.run("modprobe", "xt_TPROXY"); e != nil {
		return fmt.Errorf("TPROXY: %s", limited(out))
	}
	_, _ = s.run("modprobe", "ipt_REJECT")
	if out, e := s.run("ip", "route", "replace", "local", "0.0.0.0/0", "dev", "lo", "table", routerenv.RouteTable); e != nil {
		return fmt.Errorf("маршрут: %s", limited(out))
	}
	if out, _ := s.run("ip", "rule", "show"); !strings.Contains(string(out), "fwmark "+routerenv.Mark+" lookup "+routerenv.RouteTable) {
		if out, e := s.run("ip", "rule", "add", "pref", "10", "fwmark", routerenv.Mark, "table", routerenv.RouteTable); e != nil {
			return fmt.Errorf("правило маршрута: %s", limited(out))
		}
	}
	nat, udp, input := buildPolicyRules(st, s.groupRegistry(), exclusionsFrom(s.natListings()))
	for _, v := range policyChains(nat, udp, input) {
		if e = s.installBody(v.table, v.top, v.a, v.b, v.rules); e != nil {
			return e
		}
		if err := s.checkHook(v.lanChain); err != nil {
			if errors.Is(err, errDiagnosticIncomplete) {
				return err
			}
			if out, e := s.run("iptables", v.hookArgs("-I")...); e != nil {
				return fmt.Errorf("LAN-hook: %s", limited(out))
			}
		}
	}
	return atomicWrite(s.runtimePath("device-digest"), []byte(digest))
}
func (s *Server) expandedChain(v lanChain) string {
	out, _ := s.run("iptables", "-t", v.table, "-S", v.top)
	text := string(out)
	for _, name := range []string{v.a, v.b} {
		if strings.Contains(text, "-j "+name) {
			b, _ := s.run("iptables", "-t", v.table, "-S", name)
			text += "\n" + string(b)
		}
	}
	return text
}
func (s *Server) upgradeGroupPolicy() error {
	marker := filepath.Join(s.dir, "policy-v130.ready")
	if _, e := os.Stat(marker); e == nil {
		return nil
	}
	st, e := s.state()
	if e != nil {
		return e
	}
	if _, e = s.apply(st, s.revision()); e != nil {
		return e
	}
	return atomicWrite(marker, []byte("ready\n"))
}

// Labels and never-active disabled groups do not mutate live rules.
func policyChanged(a, b State) bool {
	if string(jsonBytes(a.Policy)) != string(jsonBytes(b.Policy)) {
		return true
	}
	signature := func(st State) string {
		m := map[string]any{}
		for _, g := range st.Groups {
			if g.Enabled {
				m[g.ID] = struct {
					Domains []string
					QUIC    bool
				}{g.Domains, (g.BlockQUIC == nil && g.ID == "youtube") || (g.BlockQUIC != nil && *g.BlockQUIC)}
			}
		}
		return string(jsonBytes(m))
	}
	return signature(a) != signature(b)
}
