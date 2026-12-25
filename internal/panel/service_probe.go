package panel

import (
	"context"
	"darkls-panel/internal/routerenv"
	"errors"
	"net"
	"net/http"
	"net/url"
	"time"
)

var serviceDomains = map[string]string{"chatgpt": "chatgpt.com", "youtube": "www.youtube.com", "instagram": "www.instagram.com", "discord": "discord.com", "gemini": "gemini.google.com", "twitter": "x.com", "grok": "grok.com", "telegram": "telegram.org"}

type ServiceResult struct {
	Domain     string `json:"domain"`
	State      string `json:"state"`
	Message    string `json:"message"`
	HTTP       int    `json:"http,omitempty"`
	DurationMS int64  `json:"duration_ms"`
}

func classifyServiceResponse(domain string, resp *http.Response, err error) ServiceResult {
	r := ServiceResult{Domain: domain}
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			r.State = "timeout"
			r.Message = "Тайм-аут HTTPS через VPN"
		} else {
			r.State = "connection_error"
			r.Message = "Ошибка HTTPS через VPN: " + redact(err.Error())
		}
		return r
	}
	r.HTTP = resp.StatusCode
	switch {
	case resp.Header.Get("Cf-Mitigated") == "challenge":
		r.State = "challenge"
		r.Message = "Cloudflare требует проверку в браузере; сервер доступен"
	case resp.StatusCode >= 200 && resp.StatusCode < 400:
		r.State = "responded"
		r.Message = "Сайт ответил по HTTPS через VPN"
	default:
		r.State = "http_error"
		r.Message = "Сайт ответил с HTTP-ошибкой; это не доказывает сбой туннеля"
	}
	return r
}
func checkService(ctx context.Context, domain string) ServiceResult {
	_, result := probeServiceHost(ctx, domain, 5*time.Second)
	return result
}

// DNS and the HTTPS probe describe a single sample. Dependency reports reuse
// both the addresses and this result instead of probing the same host again.
func probeServiceHost(ctx context.Context, domain string, dnsBudget time.Duration) ([]net.IP, ServiceResult) {
	started := time.Now()
	dnsCtx, cancel := context.WithTimeout(ctx, dnsBudget)
	ips, err := lookupRouterDNS(dnsCtx, routerenv.HelperDNS, domain)
	cancel()
	if err != nil || len(ips) == 0 {
		message := "Нет IPv4-ответа"
		if err != nil {
			message = "DNS роутера: " + redact(err.Error())
		}
		return nil, ServiceResult{Domain: domain, State: "dns_error", Message: message, DurationMS: time.Since(started).Milliseconds()}
	}
	roots := sharedRoots()
	proxy, _ := url.Parse("socks5h://" + routerenv.SOCKSAddress)
	client, tr := newProbeClient(proxy, roots)
	defer tr.CloseIdleConnections()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+domain+"/", nil)
	req.Header.Set("User-Agent", "DARKLS-VPN-Diagnostics/1.1.1")
	resp, e := client.Do(req)
	if resp != nil {
		defer resp.Body.Close()
	}
	result := classifyServiceResponse(domain, resp, e)
	result.DurationMS = time.Since(started).Milliseconds()
	return ips, result
}
func (s *Server) serviceProbe(w http.ResponseWriter, r *http.Request) {
	releaseDiagnostic, err := s.diagnostics.manual(r.Context(), "проверка доступности сервиса")
	if err != nil {
		fail(w, 409, err)
		return
	}
	defer releaseDiagnostic()
	var req struct {
		Service string `json:"service"`
	}
	if e := decode(w, r, &req); e != nil {
		fail(w, 400, e)
		return
	}
	domain, ok := serviceDomains[req.Service]
	if !ok {
		fail(w, 400, errors.New("выберите сервис из списка"))
		return
	}
	if s.disabled() {
		fail(w, 409, errors.New("VPN выключен"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	result := checkService(ctx, domain)
	if r.Context().Err() != nil {
		return
	}
	s.recordService(req.Service, result)
	appendEvent("service_probe", domain+": "+result.State)
	respond(w, 200, result)
}
