package panel

import (
	"context"
	"errors"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type serverChoice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type serverLatency struct {
	ID     string `json:"id"`
	Millis int64  `json:"ms"`
	Online bool   `json:"online"`
	TCP    bool   `json:"tcp"`
}

func (s *Server) validatePool(p Preferences) error {
	if len(p.Pool) == 0 {
		if p.AutoFailover && !s.backupConfigured() {
			return errors.New("сначала выберите сохранённый сервер или настройте резерв")
		}
		return nil
	}
	items, err := s.connections()
	if err != nil {
		return err
	}
	available := map[string]bool{}
	for _, item := range items {
		available[item.ID] = true
	}
	for _, id := range p.Pool {
		if !available[id] {
			return errors.New("список серверов изменился, обновите страницу")
		}
		delete(available, id)
	}
	return nil
}

// TCP latency (including name resolution) orders candidates. The actual
// switchover always requires a second, isolated end-to-end tunnel check.
func measureServers(ctx context.Context, items []SavedConnection) []serverLatency {
	results := make([]serverLatency, len(items))
	var wg sync.WaitGroup
	for worker := range min(4, len(items)) {
		wg.Go(func() {
			for i := worker; i < len(items); i += 4 {
				item := items[i]
				out := item.Outbound
				row := serverLatency{ID: item.ID, TCP: out["protocol"] != "hysteria"}
				if row.TCP && ctx.Err() == nil {
					host, port := outboundEndpoint(out)
					d := net.Dialer{Timeout: 2 * time.Second}
					started := time.Now()
					conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
					if err == nil {
						row.Online = true
						row.Millis = time.Since(started).Milliseconds()
						conn.Close()
					}
				}
				results[i] = row
			}
		})
	}
	wg.Wait()
	return results
}

func rankedServers(samples []serverLatency) []serverLatency {
	rows := slices.DeleteFunc(samples, func(r serverLatency) bool { return r.TCP && !r.Online })
	slices.SortStableFunc(rows, func(a, b serverLatency) int {
		if a.TCP != b.TCP {
			if a.TCP {
				return -1
			}
			return 1
		}
		return int(a.Millis - b.Millis)
	})
	return rows
}
func (s *Server) failover() error {
	pref := s.preferences()
	items, err := s.connections()
	if err != nil && !s.backupConfigured() {
		return err
	}
	candidates := []SavedConnection{}
	var backup map[string]any
	if readJSON(s.profilePath("backup"), &backup) == nil && len(backup) > 0 {
		candidates = append(candidates, SavedConnection{ID: "backup", Outbound: backup})
	}
	for _, item := range items {
		if slices.Contains(pref.Pool, item.ID) {
			candidates = append(candidates, item)
		}
	}
	byID := map[string]map[string]any{}
	seen := map[string]bool{s.activeConnectionID(): true}
	candidates = slices.DeleteFunc(candidates, func(c SavedConnection) bool {
		key := s.connectionID(c.Outbound)
		if seen[key] {
			return true
		}
		seen[key] = true
		byID[c.ID] = c.Outbound
		return false
	})
	if len(candidates) == 0 {
		return errors.New("нет другого разрешённого сервера")
	}
	path := s.runtimePath("last-failover")
	b, _ := os.ReadFile(path)
	last, _ := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
	now := bootSeconds()
	if last > 0 && float64(now)-last < 300 {
		return errors.New("интервал между переключениями 5 минут")
	}
	if now <= 0 {
		return errors.New("недоступно время работы роутера")
	}
	if err = atomicWrite(path, []byte(strconv.FormatInt(now, 10))); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(s.networkContext(), 35*time.Second)
	defer cancel()
	ranked := rankedServers(measureServers(ctx, candidates))
	for _, row := range ranked[:min(2, len(ranked))] {
		out := byID[row.ID]
		test, stop := context.WithTimeout(ctx, 12*time.Second)
		err = s.networkOperation(test).testOutbound(test, out)
		stop()
		if err != nil || ctx.Err() != nil {
			continue
		}
		name := "saved"
		if row.ID == "backup" {
			name = "backup"
		}
		if deadline, ok := s.networkContext().Deadline(); ok && time.Until(deadline) < 25*time.Second {
			return errDiagnosticIncomplete
		}
		return s.applyVerifiedChannel(name, out, "automatic")
	}
	return errors.New("резервные каналы не прошли проверку")
}
