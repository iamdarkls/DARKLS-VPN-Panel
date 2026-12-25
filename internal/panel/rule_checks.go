package panel

import (
	"context"
	"darkls-panel/internal/routerenv"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Canonicalize complete option/argument pairs, never individual tokens. Sorting
// tokens alone could mistake swapped source and destination for the same rule.
var ruleArity = map[string]int{"-p": 1, "-s": 1, "-d": 1, "-i": 1, "-o": 1, "-m": 1, "-j": 1, "--match-set": 2, "--dport": 1, "--sport": 1, "--dports": 1, "--mark": 1, "--to-ports": 1, "--on-port": 1, "--on-ip": 1, "--tproxy-mark": 1, "--reject-with": 1}

func canonicalRule(line string) string {
	f := strings.Fields(line)
	if len(f) > 2 && f[0] == "-A" {
		f = f[2:]
	}
	groups := []string{}
	for i := 0; i < len(f); {
		start := i
		if f[i] == "!" {
			i++
			if i == len(f) {
				return line
			}
		}
		n, ok := ruleArity[f[i]]
		if !ok || i+n >= len(f) {
			return line
		}
		end := i + n + 1
		if f[i] == "-m" && (f[i+1] == "tcp" || f[i+1] == "udp") {
			i = end
			continue
		}
		groups = append(groups, strings.Join(f[start:end], " "))
		i = end
	}
	sort.Strings(groups)
	return strings.Join(groups, " | ")
}
func (s *Server) checkRoutingOnly() error {
	ctx, cancel := context.WithTimeout(s.networkContext(), 8*time.Second)
	defer cancel()
	err := s.networkOperation(ctx).checkRoutingWithin()
	if ctx.Err() != nil {
		return fmt.Errorf("%w: %v", errDiagnosticIncomplete, ctx.Err())
	}
	return err
}
func (s *Server) checkRoutingWithin() error {
	if err := s.checkLANHooks(); err != nil {
		return err
	}
	rules, _ := s.run("ip", "rule", "show")
	if !strings.Contains(string(rules), "fwmark "+routerenv.Mark+" lookup "+routerenv.RouteTable) {
		return errors.New("нет policy rule")
	}
	route, _ := s.run("ip", "route", "show", "table", routerenv.RouteTable)
	if !strings.Contains(string(route), "local default") || !strings.Contains(string(route), "dev lo") {
		return errors.New("нет local route")
	}
	st, e := s.state()
	if e != nil {
		return e
	}
	// Inspect each NAT chain once, including endpoint exclusions.
	listings := s.natListings()
	readChain := func(table, name string) string {
		if table == "nat" {
			return listings[name]
		}
		out, _ := s.run("iptables", "-t", table, "-S", name)
		return string(out)
	}
	nat, udp, input := buildPolicyRules(st, s.groupRegistry(), exclusionsFrom(listings))
	for _, v := range policyChains(nat, udp, input) {
		listing := readChain(v.table, v.top)
		body := ""
		topRules := []string{}
		for _, line := range strings.Split(listing, "\n") {
			if !strings.HasPrefix(line, "-A "+v.top+" ") {
				continue
			}
			topRules = append(topRules, line)
			f := strings.Fields(line)
			if len(f) == 4 && f[2] == "-j" && (f[3] == v.a || f[3] == v.b) {
				body = f[3]
			}
		}
		if body == "" || len(topRules) < 1 || len(topRules) > 2 {
			return fmt.Errorf("нет активной цепочки группы %s", v.top)
		}
		if canonicalRule(topRules[len(topRules)-1]) != canonicalRule("-j "+body) {
			return fmt.Errorf("неверный порядок входа %s", v.top)
		}
		if len(topRules) == 2 {
			if v.lanChain == inputChain || st.Policy.Mode == "all" || canonicalRule(topRules[0]) != canonicalRule(strings.Join(v.rules[0], " ")) {
				return fmt.Errorf("лишнее правило входа %s", v.top)
			}
		}
		listing = readChain(v.table, body)
		if !orderedPolicyMatches(listing, body, v.rules) {
			return fmt.Errorf("неполные правила или неверный порядок %s", v.top)
		}

	}
	return nil
}

func orderedPolicyMatches(listing, chain string, want []firewallRule) bool {
	actual := []string{}
	for _, line := range strings.Split(listing, "\n") {
		if strings.HasPrefix(line, "-A "+chain+" ") {
			actual = append(actual, canonicalRule(line))
		}
	}
	if len(actual) != len(want) {
		return false
	}
	for i, r := range want {
		if actual[i] != canonicalRule(strings.Join(r, " ")) {
			return false
		}
	}
	return true
}
