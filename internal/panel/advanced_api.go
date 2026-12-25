package panel

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"time"
)

var advancedPaths = map[string]bool{"/api/server-latency": true, "/api/device-repair": true, "/api/report": true, "/api/connectivity": true, "/api/recover-part": true, "/api/dependencies": true, "/api/service-history": true, "/api/preview": true, "/api/timer": true, "/api/quic-observation": true, "/api/storage": true, "/api/storage-delete": true, "/api/cleanup-settings": true, "/api/cleanup-now": true, "/api/preferences": true, "/api/profiles": true, "/api/profile-save": true, "/api/profile-switch": true, "/api/xhttp-benchmark": true, "/api/xhttp-apply": true, "/api/load-test": true}

func (s *Server) advancedAPI(w http.ResponseWriter, r *http.Request) bool {

	if !advancedPaths[r.URL.Path] {
		return false
	}
	get := r.URL.Path == "/api/report" || r.URL.Path == "/api/service-history" || r.URL.Path == "/api/storage" || r.URL.Path == "/api/profiles" || (r.URL.Path == "/api/preferences" && r.Method == "GET")
	if (get && r.Method != "GET") || (!get && r.Method != "POST") {
		w.WriteHeader(405)
		return true
	}
	if get {
		switch r.URL.Path {
		case "/api/report":
			releaseDiagnostic, err := s.diagnostics.manual(r.Context(), diagnosticLabel(r.URL.Path))
			if err != nil {
				fail(w, 409, err)
				break
			}
			defer releaseDiagnostic()
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Content-Disposition", `attachment; filename="darkls-diagnostic-report.json"`)
			_, _ = w.Write(s.report())
		case "/api/service-history":
			history := s.serviceHistory()
			history["timeline"] = s.stabilityHistory()
			respond(w, 200, history)
		case "/api/storage":
			respond(w, 200, s.storageStatus())
		case "/api/profiles":
			respond(w, 200, s.controlOptions())
		case "/api/preferences":
			respond(w, 200, s.preferences())
		}
		return true
	}
	if r.URL.Path == "/api/preview" {
		var req struct {
			State    State  `json:"state"`
			Revision string `json:"revision"`
		}
		if e := decode(w, r, &req); e != nil {
			fail(w, 400, e)
			return true
		}
		s.mutation.Lock()
		defer s.mutation.Unlock()
		if req.Revision != s.revision() {
			fail(w, 409, errors.New("настройки изменились; обновите страницу"))
			return true
		}
		next, e := validate(req.State)
		if e != nil {
			fail(w, 400, e)
			return true
		}
		old, e := s.state()
		if e != nil {
			fail(w, 500, e)
			return true
		}
		respond(w, 200, previewChanges(old, next))
		return true
	}
	// Read-only network diagnostics share one slot; they cannot stack processes.
	if r.URL.Path == "/api/server-latency" || r.URL.Path == "/api/connectivity" || r.URL.Path == "/api/dependencies" || r.URL.Path == "/api/xhttp-benchmark" || r.URL.Path == "/api/load-test" {
		releaseDiagnostic, err := s.diagnostics.manual(r.Context(), diagnosticLabel(r.URL.Path))
		if err != nil {
			fail(w, 409, err)
			return true
		}
		defer releaseDiagnostic()
		switch r.URL.Path {
		case "/api/server-latency":
			list, e := s.connections()
			if e != nil {
				fail(w, 400, e)
				break
			}
			respond(w, 200, measureServers(r.Context(), list))
		case "/api/connectivity":
			c := s.networkOperation(r.Context()).collectConnectivity(true)
			s.saveConnectivity(c)
			respond(w, 200, c)
		case "/api/dependencies":
			var req struct {
				Service string `json:"service"`
			}
			if e := decode(w, r, &req); e != nil {
				fail(w, 400, e)
				break
			}
			ctx, cancel := context.WithTimeout(r.Context(), 75*time.Second)
			defer cancel()
			d, e := s.dependencies(ctx, req.Service)
			if errors.Is(e, errDiagnosticIncomplete) {
				fail(w, 504, e)
			} else if e != nil {
				fail(w, 400, e)
			} else {
				respond(w, 200, d)
			}
		case "/api/xhttp-benchmark":
			release, e := s.pause()
			if e != nil {
				fail(w, 409, e)
				break
			}
			defer release()
			ctx, cancel := context.WithTimeout(r.Context(), 130*time.Second)
			defer cancel()
			d, e := s.benchmarkXHTTP(ctx)
			if e != nil {
				fail(w, 400, e)
			} else {
				respond(w, 200, map[string]any{"results": d, "note": "Три профиля по очереди, в каждом три параллельных HTTPS-запроса и загрузка на отдельном процессе Xray. Рабочая конфигурация не менялась. Сравнение не доказывает стабильность за длительное время; повторите на своей линии в разное время суток."})
			}
		case "/api/load-test":
			var req struct {
				Via string `json:"via"`
			}
			if e := decode(w, r, &req); e != nil {
				fail(w, 400, e)
				break
			}
			ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
			defer cancel()
			d, e := s.loadExperiment(ctx, req.Via)
			if e != nil {
				fail(w, 400, e)
			} else {
				respond(w, 200, d)
			}
		}
		return true
	}
	if !s.mutation.TryLock() {
		fail(w, 409, errors.New("другая операция уже выполняется"))
		return true
	}
	defer s.mutation.Unlock()
	// State applications take their own shared process lock.
	if r.URL.Path == "/api/timer" {
		var req struct {
			Group    string `json:"group"`
			Minutes  int    `json:"minutes"`
			QUIC     *bool  `json:"quic"`
			Revision string `json:"revision"`
		}
		if e := decode(w, r, &req); e != nil {
			fail(w, 400, e)
			return true
		}
		if e := s.temporaryGroup(req.Group, req.Minutes, req.QUIC, req.Revision); e != nil {
			fail(w, 400, e)
		} else {
			respond(w, 200, map[string]bool{"ok": true})
		}
		return true
	}
	if r.URL.Path == "/api/quic-observation" {
		var req struct {
			Group   string `json:"group"`
			Verdict string `json:"verdict"`
		}
		if e := decode(w, r, &req); e != nil {
			fail(w, 400, e)
			return true
		}
		if e := s.saveQuicObservation(req.Group, req.Verdict); e != nil {
			fail(w, 400, e)
		} else {
			respond(w, 200, map[string]bool{"ok": true})
		}
		return true
	}
	release, e := s.pause()
	if e != nil {
		fail(w, 409, e)
		return true
	}
	defer release()
	switch r.URL.Path {
	case "/api/preferences":
		var req struct {
			Preferences Preferences `json:"preferences"`
			Password    string      `json:"password"`
		}
		if e = decode(w, r, &req); e == nil {
			e = s.currentPassword(r, req.Password)
		}
		if e == nil {
			p := req.Preferences
			if p.Interval < 120 || p.Interval > 3600 {
				e = errors.New("интервал от 120 до 3600 секунд")
			} else if e = s.validatePool(p); e == nil {
				e = atomicWrite(filepath.Join(s.dir, "preferences.json"), jsonBytes(p))
			}
		}
	case "/api/cleanup-settings", "/api/cleanup-now":
		var req struct {
			Password string `json:"password"`
			Enabled  bool   `json:"enabled"`
		}
		if e = decode(w, r, &req); e == nil {
			e = s.currentPassword(r, req.Password)
		}
		if e == nil {
			if r.URL.Path == "/api/cleanup-settings" {
				e = atomicWrite(s.corePath("cleanup-settings.json"), jsonBytes(CleanupSettings{Enabled: req.Enabled}))
			} else {
				var result CleanupResult
				result, e = s.cleanupOld(time.Now())
				if e == nil {
					respond(w, 200, result)
					return true
				}
			}
		}
	case "/api/storage-delete":
		var req struct {
			ID          string `json:"id"`
			Password    string `json:"password"`
			Acknowledge bool   `json:"acknowledge"`
		}
		if e = decode(w, r, &req); e == nil {
			e = s.currentPassword(r, req.Password)
		}
		if e == nil && !req.Acknowledge {
			e = errors.New("подтвердите потерю выбранной копии")
		}
		if e == nil {
			e = s.deleteStorage(req.ID)
		}
	case "/api/device-repair":
		var req struct {
			MAC     string `json:"mac"`
			IP      string `json:"ip"`
			Cleanup bool   `json:"cleanup"`
		}
		if e = decode(w, r, &req); e != nil {
			break
		}
		if req.MAC == "" || !validLANIP(req.IP) {
			e = errors.New("укажите устройство и адрес")
			break
		}
		done, err := s.diagnostics.manual(r.Context(), "восстановление устройства")
		if err != nil {
			fail(w, 409, err)
			return true
		}
		defer done()
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		var result repairResult
		result, e = s.networkOperation(ctx).recoverClients(ctx, req.MAC, req.IP, req.Cleanup)
		if e == nil {
			respond(w, 200, result)
			return true
		}
	case "/api/recover-part":
		var req struct {
			Component string `json:"component"`
			Password  string `json:"password"`
		}
		if e = decode(w, r, &req); e != nil {
			break
		}
		if req.Component == "xray" {
			e = s.currentPassword(r, req.Password)
		}
		if e != nil {
			break
		}
		if s.disabled() {
			e = errors.New("VPN выключен")
			break
		}
		releaseDiagnostic, err := s.diagnostics.manual(r.Context(), diagnosticLabel(r.URL.Path))
		if err != nil {
			fail(w, 409, err)
			return true
		}
		defer releaseDiagnostic()
		switch req.Component {
		case "auto":
			e = s.networkOperation(r.Context()).recoverComponents("Ручная диагностика")
		case "dns":
			e = s.networkOperation(r.Context()).reloadDNS()
		case "rules":
			e = s.networkOperation(r.Context()).repairRouting()
		case "xray":
			e = s.networkOperation(r.Context()).restartMainXray()
		default:
			e = errors.New("неверный компонент")
		}
		if e == nil && req.Component != "auto" {
			ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
			c := Connectivity{Clock: time.Now().Year() >= 2025, Errors: map[string]string{}, Actions: []string{"Ручное действие: " + req.Component}}
			e = s.networkOperation(ctx).confirmRecovery(&c, "Ручное действие: "+req.Component)
			cancel()
			s.saveConnectivity(c)
		}
		if e == nil {
			appendEvent("manual_repair", "Ручная проверка или восстановление: "+req.Component)
		} else {
			appendEvent("recovery_failed", "Ручное восстановление: "+s.scrub(e.Error()))
		}
	case "/api/profile-save", "/api/profile-switch", "/api/xhttp-apply":
		var req struct {
			Password string `json:"password"`
			Outbound string `json:"outbound"`
			Profile  string `json:"profile"`
			Preset   string `json:"preset"`
		}
		if e = decode(w, r, &req); e == nil {
			e = s.currentPassword(r, req.Password)
		}
		if e != nil {
			break
		}
		releaseDiagnostic, err := s.diagnostics.manual(r.Context(), diagnosticLabel(r.URL.Path))
		if err != nil {
			fail(w, 409, err)
			return true
		}
		defer releaseDiagnostic()
		ctx, cancel := context.WithTimeout(r.Context(), 75*time.Second)
		defer cancel()
		switch r.URL.Path {
		case "/api/profile-save":
			e = s.saveBackup(ctx, req.Outbound)
		case "/api/profile-switch":
			e = s.switchProfile(ctx, req.Profile)
		case "/api/xhttp-apply":
			e = s.applyTuning(ctx, req.Preset)
		}
	}
	if e != nil {
		fail(w, 400, errors.New(s.scrub(e.Error())))
	} else {
		respond(w, 200, map[string]bool{"ok": true})
	}
	return true
}
