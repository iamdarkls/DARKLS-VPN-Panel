package panel

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMonitorResumesAfterRestart(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	m := Monitor{lastDeep: now, lastProbe: now, stable: 5}
	up := func(context.Context) error { return nil }
	good := func() error { return nil }
	fail := func() error { return errors.New("tunnel offline") }
	m.observe(ctx, now.Add(30*time.Second), up, good, func() error { t.Fatal("unnecessary probe"); return nil })
	m.observe(ctx, now.Add(time.Minute), up, good, fail)
	if m.clientsPending || !m.hadFailure {
		t.Fatal("cleanup before reconnection")
	}
	m.observe(ctx, now.Add(75*time.Second), up, good, good)
	if !m.clientsPending || m.hadFailure {
		t.Fatal("missed tunnel recovery")
	}
	m.clientsPending = false
	missing := func(context.Context) error { return errors.New("Xray stopped") }
	if _, structural := m.observe(ctx, now.Add(90*time.Second), missing, good, good); !structural {
		t.Fatal("missing process")
	}
	m.observe(ctx, now.Add(105*time.Second), up, good, good)
	if !m.clientsPending {
		t.Fatal("missing client recovery after restart")
	}
	old := processSample{"88", "100", 10, 100}
	if processCPU(old, processSample{"88", "101", 30, 200}) != nil {
		t.Fatal("PID reused")
	}
	if got := processCPU(old, processSample{"88", "100", 30, 200}); got == nil || *got != 20 {
		t.Fatal(got)
	}
}

func TestOnlyRepeatedUnansweredDeviceTupleIsDeleted(t *testing.T) {
	line := "ipv4 2 udp 17 20 src=192.168.50.2 dst=8.8.8.8 sport=51200 dport=443 packets=1 bytes=77 [UNREPLIED] src=8.8.8.8 dst=192.168.50.2 sport=443 dport=51200 packets=0 bytes=0\n"
	other := strings.ReplaceAll(line, "50.2", "50.3")
	dns := strings.ReplaceAll(line, "dport=443", "dport=53")
	answered := strings.ReplaceAll(line, "[UNREPLIED]", "[ASSURED]")
	first := scanFlows(strings.NewReader(line + other + dns))
	stats := first.Clients["192.168.50.2"]
	if stats == nil || stats.Flows != 2 || stats.Sent != 154 || !stats.Accounted || stats.Waiting != 1 {
		t.Fatal(stats)
	}
	owner := map[string]string{"192.168.50.2": "phone"}
	targets := func(second string, active map[string]string, rules string) []udpFlow {
		return pendingTargets(owner, active, first.pending, scanFlows(strings.NewReader(second)).pending, rules)
	}
	if len(targets(answered+other, owner, "")) != 0 || len(targets(line, map[string]string{"192.168.50.2": "other"}, "")) != 0 || len(targets(line, owner, "-A DV_NAT -d 8.8.8.8/32 -j RETURN")) != 0 {
		t.Fatal("answered, reassigned or bypassed flow selected")
	}
	s, runner := fixture(t)
	result := repairResult{}
	state := State{Groups: []Group{{ID: "test", Enabled: true}}}
	if err := s.deleteTargets(context.Background(), state, targets(line+other, owner, ""), &result); err != nil {
		t.Fatal(err)
	}
	if result.Cleared != 1 || runner.calls[len(runner.calls)-1] != "conntrack -D -f ipv4 -p udp -s 192.168.50.2 -d 8.8.8.8 --sport 51200 --dport 443" {
		t.Fatal(result, runner.calls)
	}
	state.Groups[0].BlockQUIC = boolRef(true)
	if s.udpDestination(context.Background(), state, "8.8.8.8") {
		t.Fatal("intentionally rejected QUIC")
	}
}

func TestWeekHistoryClipsUnobservedIntervals(t *testing.T) {
	var h timeline
	h.sample(890, "")
	h.sample(910, "failed")
	h.sample(935, "")
	h.sample(950, "failed")
	h.sample(1500, "")
	if len(h.Incidents) != 2 || h.Incidents[0].End != 935 || h.Incidents[1].End != 1050 {
		t.Fatal(h)
	}
	bins := h.series(1500, 3600, 24)
	if bins[23].Observed != 160 || bins[23].Failed != 125 {
		t.Fatal(bins[23])
	}
	h.sample(1500+weekSeconds+bucketSeconds, "")
	if len(h.Incidents) > 0 || len(h.Buckets) > 0 {
		t.Fatal("expired history retained")
	}
}

func TestLatencyAndScheduledBackup(t *testing.T) {
	s, _ := fixture(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	item := SavedConnection{ID: "a", Name: "local", Outbound: map[string]any{"settings": map[string]any{"address": "127.0.0.1", "port": l.Addr().(*net.TCPAddr).Port}}}
	if err = s.writeConnections([]SavedConnection{item}); err != nil {
		t.Fatal(err)
	}
	if s.validatePool(Preferences{Pool: []string{"a"}}) != nil || s.validatePool(Preferences{Pool: []string{"unknown"}}) == nil {
		t.Fatal("pool membership")
	}
	rows := measureServers(context.Background(), []SavedConnection{item})
	if !rows[0].Online {
		t.Fatal(rows)
	}
	rows = rankedServers([]serverLatency{{ID: "slow", TCP: true, Online: true, Millis: 80}, {ID: "offline", TCP: true}, {ID: "fast", Online: true, TCP: true, Millis: 5}})
	if len(rows) != 2 || rows[0].ID != "fast" {
		t.Fatal(rows)
	}
	base := t.TempDir()
	now := time.Now()
	st, err := s.state()
	if err != nil {
		t.Fatal(err)
	}
	if err = saveSettings(base, now, st); err != nil {
		t.Fatal(err)
	}
	if err = saveSettings(base, now, State{}); err != nil {
		t.Fatal(err)
	}
	var copy State
	if readJSON(filepath.Join(base, settingsDir, backupName(now.Weekday())), &copy) != nil || len(copy.Groups) == 0 || latestBackup(base) == 0 {
		t.Fatal("daily backup overwritten")
	}
	link := t.TempDir()
	if err = os.Symlink(base, filepath.Join(link, settingsDir)); err != nil {
		t.Fatal(err)
	}
	if saveSettings(link, now, st) == nil {
		t.Fatal("followed symlink")
	}
}
