package panel

import (
	"context"
	"fmt"
	"path/filepath"
	"time"
)

// Build the Telegram set off to the side, then swap atomically. Domain-based
// sets are deliberately preserved: clients can cache DNS longer than dnsmasq.
func (s *Server) syncTelegramSet() error {
	prefixes, err := s.telegramPrefixes()
	if err != nil {
		return err
	}
	for _, args := range [][]string{
		{"create", "darkls_tg", "hash:net", "family", "inet", "-exist"},
		{"create", "darkls_tg_next", "hash:net", "family", "inet", "-exist"},
		{"flush", "darkls_tg_next"},
	} {
		if out, e := s.run("ipset", args...); e != nil {
			return fmt.Errorf("Telegram IP set: %s", limited(out))
		}
	}
	defer s.run("ipset", "destroy", "darkls_tg_next")
	for _, prefix := range prefixes {
		if out, e := s.run("ipset", "add", "darkls_tg_next", prefix, "-exist"); e != nil {
			return fmt.Errorf("Telegram network: %s", limited(out))
		}
	}
	if out, e := s.run("ipset", "swap", "darkls_tg_next", "darkls_tg"); e != nil {
		return fmt.Errorf("Telegram set swap: %s", limited(out))
	}
	return nil
}

func (s *Server) reloadRouting(dnsChanged, telegramChanged bool) error {
	if s.disabled() {
		return nil
	}
	if telegramChanged {
		if e := s.syncTelegramSet(); e != nil {
			return e
		}
	}
	if dnsChanged {
		return s.reloadDNS()
	}
	return nil
}

// The HTTP client may disconnect while DNS is down. Let the helper finish
// replacing its process under the caller's lock, with its own short deadline.
func (s *Server) reloadDNS() error {
	parent := s.networkContext()
	if err := parent.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 15*time.Second)
	defer cancel()
	if out, err := s.runner.Run(ctx, "sh", filepath.Join(s.dir, "reload-dns.sh")); err != nil {
		return fmt.Errorf("перезагрузка DNS: %w %s", err, limited(out))
	}
	return nil
}

// Rebuilding firewall chains alone can leave a newly recreated Telegram
// network set empty. Restore its saved prefixes before attaching the hooks.
func (s *Server) repairRouting() error {
	if s.disabled() {
		return nil
	}
	if err := s.syncTelegramSet(); err != nil {
		return err
	}
	return s.syncGroupRouting()
}
