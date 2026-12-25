package panel

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Compare kernel state, not just the DHCP digest. ipset save is read once
// per set and never used for the unbounded DNS cache.
func (s *Server) setMatches(name string, want []string) (bool, error) {
	out, err := s.run("ipset", "save", name)
	if err != nil {
		if strings.Contains(string(out), "does not exist") {
			return false, nil
		}
		return false, fmt.Errorf("проверка %s: %w", name, err)
	}
	found := map[string]bool{}
	created := false
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[1] != name {
			continue
		}
		switch f[0] {
		case "create":
			created = true
		case "add":
			found[f[2]] = true
		}
	}
	if !created {
		return false, errors.New("не удалось прочитать состав IP-набора")
	}
	if len(found) != len(want) {
		return false, nil
	}
	for _, ip := range want {
		if !found[ip] {
			return false, nil
		}
	}
	return true, nil
}
func (s *Server) refreshDevices(p DevicePolicy) error {
	if p.Mode == "all" {
		return nil
	}
	ips, digest, _ := s.devicePlan(p)
	same, err := s.setMatches("darkls_devices", ips)
	if err != nil || same {
		return err
	}
	if err = s.replaceDeviceSet(p, ips); err != nil {
		return err
	}
	appendEvent("devices", "Исправлен набор IP устройств")
	return atomicWrite(s.runtimePath("device-digest"), []byte(digest))
}
func (s *Server) telegramPrefixes() ([]string, error) {
	data, err := os.ReadFile(filepath.Join(s.root, "telegram-networks.txt"))
	if err != nil {
		return nil, err
	}
	var prefixes []string
	seen := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		prefix, e := netip.ParsePrefix(line)
		if e != nil || !prefix.Addr().Is4() {
			return nil, errors.New("неверная подсеть Telegram")
		}
		key := prefix.Masked().String()
		if prefix.Bits() == 32 {
			key = prefix.Addr().String()
		}
		if !seen[key] {
			prefixes = append(prefixes, key)
			seen[key] = true
		}
	}
	return prefixes, nil
}
func (s *Server) auditRoutes(ctx context.Context, offset int) error {
	st, err := s.state()
	if err != nil {
		return err
	}
	if err = s.refreshDevices(st.Policy); err != nil {
		return err
	}
	prefixes, err := s.telegramPrefixes()
	if err != nil {
		return err
	}
	if len(prefixes) > 0 {
		same, e := s.setMatches("darkls_tg", prefixes)
		if e != nil {
			return e
		}
		if !same {
			if e = s.syncTelegramSet(); e != nil {
				return e
			}
			appendEvent("routes", "Восстановлены подсети Telegram")
		}
	}
	n, err := s.refreshDomains(ctx, st, offset, 1)
	if n > 0 {
		appendEvent("routes", fmt.Sprintf("Восстановлено адресов в IP-наборах: %d", n))
	}
	return err
}

// Run the slower work after releasing the read-only probe slot. Keep an
// outstanding recovery until both the process lock and diagnostic slot are free.
func (m *Monitor) maintainRoutes(parent context.Context, now time.Time) {
	s := m.server
	if !m.clientsPending && !due(now, m.lastAudit, 3*time.Minute) {
		return
	}
	if !s.mutation.TryLock() {
		return
	}
	defer s.mutation.Unlock()
	release := s.diagnostics.tryExclusive("проверка маршрутов локальной сети")
	if release == nil {
		return
	}
	defer release()
	if s.disabled() || s.pendingRecovery() || updateBusy() || coreJobActive(s.coreJob()) {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	scoped := s.networkOperation(ctx)
	unlock, err := scoped.pause()
	if err != nil {
		return
	}
	defer unlock()
	m.lastAudit = now
	if m.clientsPending {
		_, err = scoped.recoverClients(ctx, "", "", s.preferences().AutoUDP)
		m.clientsPending = false
		if err != nil {
			m.lastAudit = time.Time{}
		}
	} else {
		err = scoped.auditRoutes(ctx, m.auditIndex)
		m.auditIndex++
	}
	if err != nil {
		appendEvent("routes_error", s.scrub(err.Error()))
	}
}
