package panel

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
)

func TestDiagnoseQueriesRouterDNSAndIncludesDeviceRoute(t *testing.T) {
	conn, e := net.ListenPacket("udp", "127.0.0.1:10535")
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	go func() {
		buf := make([]byte, 4096)
		for {
			n, addr, e := conn.ReadFrom(buf)
			if e != nil {
				return
			}
			if n < 17 {
				continue
			}
			end := 12
			for end < n && buf[end] != 0 {
				end += 1 + int(buf[end])
			}
			end += 5
			if end > n {
				continue
			}
			reply := append([]byte{}, buf[:end]...)
			reply[2] = 0x81
			reply[3] = 0x80
			reply[6] = 0
			reply[7] = 1
			reply[8] = 0
			reply[9] = 0
			reply[10] = 0
			reply[11] = 0
			reply = append(reply, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 192, 0, 2, 5)
			conn.WriteTo(reply, addr)
		}
	}()
	s, _ := fixture(t)
	cookie, csrf := loginTest(t, s)
	w := request(s, "POST", "/api/diagnose", `{"domain":"https://www.youtube.com/watch"}`, cookie, csrf, "http://"+s.host, s.host)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var d struct {
		Domain    string `json:"domain"`
		UDPActive bool   `json:"udp_active"`
		Addresses []struct {
			IP     string `json:"ip"`
			ViaVPN bool   `json:"via_vpn"`
			UDP443 string `json:"udp_443"`
		} `json:"addresses"`
	}
	if e = json.Unmarshal(w.Body.Bytes(), &d); e != nil {
		t.Fatal(e)
	}
	if d.Domain != "www.youtube.com" || len(d.Addresses) == 0 || d.Addresses[0].IP != "192.0.2.5" || !d.Addresses[0].ViaVPN {
		t.Fatal(w.Body.String())
	}
	if !d.UDPActive || !strings.Contains(d.Addresses[0].UDP443, "QUIC запрещён") {
		t.Fatal(w.Body.String())
	}
	for _, chain := range []string{"DV_NA", "DV_NB"} {
		if !natAddressBypass("198.51.100.20", "-A "+chain+" -d 198.51.100.20/32 -j RETURN") {
			t.Fatal("ignored active exclusion in", chain)
		}
	}
	if !routeBypass("192.168.50.1") || !natAddressBypass("198.51.100.20", "-A DV_NAT -d 198.51.100.20/32 -j RETURN") || routeBypass("192.0.2.5") {
		t.Fatal("bypass precedence differs from router script")
	}
}

func TestCanceledDependencyCheckDoesNotRecordOutage(t *testing.T) {
	s, r := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := s.dependencies(ctx, "chatgpt")
	if !errors.Is(err, errDiagnosticIncomplete) || len(r.calls) != 0 || len(s.serviceHistory()["events"].([]ServiceHistory)) != 0 {
		t.Fatalf("canceled diagnostic produced a sample: %v %v", err, r.calls)
	}
}

func TestRepairRestoresInputAndTelegramWithoutRestart(t *testing.T) {
	s, fallback := fixture(t)
	r := &tableRunner{fallback: fallback, chains: map[string][][]string{
		"nat:PREROUTING": nil, "mangle:PREROUTING": nil, "filter:INPUT": nil,
	}}
	s.runner = r
	if err := s.syncGroupRouting(); err != nil {
		t.Fatal(err)
	}
	r.chains["filter:INPUT"] = nil
	if err := s.checkLANHooks(); err == nil || !strings.Contains(err.Error(), "DV_IN") {
		t.Fatal("missing INPUT hook ignored", err)
	}
	fallback.calls = nil
	if err := s.repairRouting(); err != nil {
		t.Fatal(err)
	}
	if err := s.checkLANHooks(); err != nil {
		t.Fatal(err)
	}
	calls := strings.Join(fallback.calls, "\n")
	if !strings.Contains(calls, "ipset add darkls_tg_next 149.154.160.0/20") ||
		!strings.Contains(calls, "ipset swap darkls_tg_next darkls_tg") ||
		strings.Contains(calls, "kill ") || strings.Contains(calls, "vpn.sh") {
		t.Fatal(calls)
	}
}
