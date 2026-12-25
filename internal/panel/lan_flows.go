package panel

import (
	"bufio"
	"context"
	"darkls-panel/internal/routerenv"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Summarise active IPv4 flows only. Never return destination addresses to the UI.
type trafficStats struct {
	Flows     int    `json:"flows"`
	Waiting   int    `json:"waiting"`
	Sent      uint64 `json:"sent"`
	Received  uint64 `json:"received"`
	Accounted bool   `json:"accounted"`
}
type udpFlow struct{ src, dst, port string }
type flowSnapshot struct {
	Clients   map[string]*trafficStats `json:"clients"`
	Available bool                     `json:"available"`
	Partial   bool                     `json:"partial"`
	CanDelete bool                     `json:"can_delete"`
	pending   map[udpFlow]bool
}

func scanFlows(r io.Reader) flowSnapshot {
	snap := flowSnapshot{Clients: map[string]*trafficStats{}, pending: map[udpFlow]bool{}}
	srcPrefix := "src=" + strings.TrimSuffix(routerenv.LANNetwork, "0")
	scanner := bufio.NewScanner(r)
	for lines := 0; scanner.Scan(); lines++ {
		if lines >= 16384 {
			snap.Partial = true
			break
		}
		line := scanner.Text()
		if !strings.Contains(line, srcPrefix) {
			continue
		}
		fields := strings.Fields(line)
		var src, dst, sport, dport string
		var bytes [2]uint64
		count := 0
		reply, udp, unreplied := false, false, false
		for _, field := range fields {
			key, value, _ := strings.Cut(field, "=")
			switch key {
			case "udp":
				udp = true
			case "[UNREPLIED]":
				unreplied = true
			case "src":
				if src == "" {
					src = value
				} else {
					reply = true
				}
			case "dst":
				if !reply {
					dst = value
				}
			case "sport":
				if !reply {
					sport = value
				}
			case "dport":
				if !reply {
					dport = value
				}
			case "bytes":
				if count < 2 {
					if n, e := strconv.ParseUint(value, 10, 64); e == nil {
						bytes[count] = n
						count++
					}
				}
			}
		}
		if !validLANIP(src) {
			continue
		}
		stat := snap.Clients[src]
		if stat == nil {
			stat = &trafficStats{}
			snap.Clients[src] = stat
		}
		stat.Flows++
		if count == 2 {
			stat.Sent += bytes[0]
			stat.Received += bytes[1]
			stat.Accounted = true
		}
		if !udp || !unreplied || dport != "443" || !reply || routeBypass(dst) {
			continue
		}
		addr, err := netip.ParseAddr(dst)
		port, e := strconv.ParseUint(sport, 10, 16)
		if err != nil || !addr.Is4() || e != nil || port == 0 {
			continue
		}
		stat.Waiting++
		if len(snap.pending) < 256 {
			snap.pending[udpFlow{src, dst, sport}] = true
		}
	}
	snap.Available = scanner.Err() == nil
	return snap
}

func readFlows() flowSnapshot {
	for _, name := range []string{"/proc/net/nf_conntrack", "/proc/net/ip_conntrack"} {
		f, e := os.Open(name)
		if e != nil {
			continue
		}
		snap := scanFlows(f)
		f.Close()
		_, e = exec.LookPath("conntrack")
		snap.CanDelete = e == nil && snap.Available
		return snap
	}
	return flowSnapshot{}
}

type repairResult struct {
	Checked   int  `json:"checked"`
	Cleared   int  `json:"cleared"`
	Restored  int  `json:"restored"`
	Supported bool `json:"supported"`
}

func (s *Server) eligibleClients(st State, mac, ip string) map[string]string {
	clients := map[string]string{}
	for _, d := range s.lanDevices() {
		if !d.Online || !validLANIP(d.IP) || !devicePolicyEligible(st.Policy, d.MAC) {
			continue
		}
		if mac != "" && (d.MAC != mac || d.IP != ip) {
			continue
		}
		clients[d.IP] = d.MAC
	}
	return clients
}

// Require the same LAN owner and unanswered tuple in two samples. Never
// flush a client, a protocol, or the whole connection table.
func (s *Server) clearWaiting(ctx context.Context, st State, owners map[string]string, before, after flowSnapshot, result *repairResult) error {
	if !before.CanDelete || !after.CanDelete {
		return nil
	}
	active := s.eligibleClients(st, "", "")
	nat := s.expandedChain(tcpChain)
	if !strings.Contains(nat, "--match-set darkls_vpn dst") {
		return errors.New("не удалось подтвердить активную цепочку VPN")
	}
	targets := pendingTargets(owners, active, before.pending, after.pending, nat)
	return s.deleteTargets(ctx, st, targets, result)
}

func pendingTargets(owners, active map[string]string, before, after map[udpFlow]bool, nat string) []udpFlow {
	var targets []udpFlow
	for flow := range before {
		if after[flow] && owners[flow.src] != "" && owners[flow.src] == active[flow.src] && !natAddressBypass(flow.dst, nat) {
			targets = append(targets, flow)
			if len(targets) == 16 {
				break
			}
		}
	}
	return targets
}

// Cache per destination within this short check. A rejected QUIC flow
// is expected to stay unanswered and must not trigger cleanup.
func (s *Server) deleteTargets(ctx context.Context, st State, targets []udpFlow, result *repairResult) error {
	eligible := map[string]bool{}
	for _, flow := range targets {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		result.Checked++
		if _, ok := eligible[flow.dst]; !ok {
			eligible[flow.dst] = s.udpDestination(ctx, st, flow.dst)
		}
		if !eligible[flow.dst] {
			continue
		}
		if _, err := s.runner.Run(ctx, "conntrack", "-D", "-f", "ipv4", "-p", "udp", "-s", flow.src, "-d", flow.dst, "--sport", flow.port, "--dport", "443"); err == nil {
			result.Cleared++
		} else if ctx.Err() == nil {
			return errors.New("прошивка не удалила запись UDP или сессия уже завершена")
		}
	}
	return ctx.Err()
}

func (s *Server) udpDestination(ctx context.Context, st State, ip string) bool {
	cache := map[string]bool{}
	contains := func(set string) bool {
		if hit, ok := cache[set]; ok {
			return hit
		}
		if ctx.Err() != nil {
			return false
		}
		_, err := s.runner.Run(ctx, "ipset", "test", set, ip)
		cache[set] = err == nil
		return cache[set]
	}
	if quicRejected(st, contains) {
		return false
	}
	for _, g := range st.Groups {
		if g.ID == "telegram" && g.active(time.Now().Unix()) && contains("darkls_tg") {
			return true
		}
	}
	if !contains("darkls_vpn") {
		return false
	}
	for _, g := range st.Groups {
		if g.active(time.Now().Unix()) && contains(groupSet(g.ID)) {
			return true
		}
	}
	return false
}

func (s *Server) recoverClients(ctx context.Context, mac, ip string, cleanup bool) (repairResult, error) {
	var result repairResult
	if s.disabled() || s.pendingRecovery() || updateBusy() {
		return result, errors.New("восстановление сейчас недоступно")
	}
	st, err := s.state()
	if err != nil {
		return result, err
	}
	owners := s.eligibleClients(st, mac, ip)
	if mac != "" && owners[ip] != mac {
		return result, errors.New("проверьте текущий адрес и режим устройства")
	}
	if err = s.checkLANHooks(); err != nil {
		return result, err
	}
	var before flowSnapshot
	if cleanup {
		before = readFlows()
		result.Supported = before.CanDelete
	}
	if err = s.refreshDevices(st.Policy); err != nil {
		return result, err
	}
	dnsCtx, stop := context.WithTimeout(ctx, 6*time.Second)
	result.Restored, err = s.refreshDomains(dnsCtx, st, 0, 8)
	stop()
	if cleanup && before.CanDelete && len(before.pending) > 0 && len(owners) > 0 {
		if waitErr := waitContext(ctx, 1500*time.Millisecond); waitErr == nil {
			err = errors.Join(err, s.clearWaiting(ctx, st, owners, before, readFlows(), &result))
		}
	}
	appendEvent("clients", fmt.Sprintf("После проверки клиентов восстановлено IP-правил %d, удалено записей UDP/443 без ответа %d", result.Restored, result.Cleared))
	if err == nil {
		err = ctx.Err()
	}
	return result, err
}

// Rotate through configured domains rather than resolving the entire catalogue
// on every tick. DNS answers come only from the VPN helper.
func (s *Server) refreshDomains(ctx context.Context, st State, offset, limit int) (int, error) {
	now := time.Now().Unix()
	domains := []string{}
	for _, g := range st.Groups {
		if !g.active(now) || len(g.Domains) == 0 {
			continue
		}
		host := g.Domains[0]
		if known := serviceDomains[g.ID]; known != "" {
			for _, d := range g.Domains {
				if known == d || strings.HasSuffix(known, "."+d) {
					host = known
					break
				}
			}
		}
		domains = append(domains, host)
	}
	repaired, answered := 0, 0
	var writeErr error
	for i := 0; i < min(limit, len(domains)) && ctx.Err() == nil; i++ {
		host := domains[(offset+i)%len(domains)]
		sub, cancel := context.WithTimeout(ctx, 2*time.Second)
		ips, err := lookupRouterDNS(sub, routerenv.HelperDNS, host+".")
		cancel()
		if err != nil {
			continue
		}
		if len(ips) > 0 {
			answered++
		}
		sets := []string{"darkls_vpn"}
		if youtubeDomain(host) {
			sets = append(sets, "darkls_yt")
		}
		for _, g := range st.Groups {
			if !g.active(now) {
				continue
			}
			for _, d := range g.Domains {
				if host == d || strings.HasSuffix(host, "."+d) {
					sets = append(sets, groupSet(g.ID))
					break
				}
			}
		}
		for _, ip := range ips[:min(8, len(ips))] {
			if routeBypass(ip.String()) {
				continue
			}
			for _, set := range sets {
				if ctx.Err() != nil {
					return repaired, ctx.Err()
				}
				if _, e := s.runner.Run(ctx, "ipset", "test", set, ip.String()); e != nil {
					if _, e = s.runner.Run(ctx, "ipset", "add", set, ip.String(), "-exist"); e == nil {
						repaired++
					} else {
						writeErr = errors.New("не удалось пополнить IP-наборы DNS")
					}
				}
			}
		}
	}
	if answered == 0 && len(domains) > 0 {
		return repaired, errors.New("проверка IP-наборов: нет ответа с IPv4 для выбранных доменов")
	}
	return repaired, writeErr
}
