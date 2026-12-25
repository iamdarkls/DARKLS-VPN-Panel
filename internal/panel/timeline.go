package panel

import (
	"encoding/json"
	"os"
	"time"
)

// Fifteen-minute counters keep a full week in /tmp without retaining each probe.
// Only the interval following a real probe counts, capped like the daily summary.
const bucketSeconds int64 = 900
const weekSeconds int64 = 7 * 86400
const timelinePath = "/tmp/darkls-week.json"

type availabilityBucket struct {
	At       int64 `json:"at"`
	Observed int64 `json:"observed"`
	Failed   int64 `json:"failed"`
}
type incident struct {
	Start  int64  `json:"start"`
	End    int64  `json:"end,omitempty"`
	Cause  string `json:"cause"`
	Action string `json:"action,omitempty"`
	Result string `json:"result"`
}
type timeline struct {
	Buckets   []availabilityBucket `json:"buckets"`
	Incidents []incident           `json:"incidents"`
	Last      int64                `json:"last"`
	Failed    bool                 `json:"failed"`
}

func (t *timeline) open() *incident {
	n := len(t.Incidents)
	if n == 0 || t.Incidents[n-1].End != 0 {
		return nil
	}
	return &t.Incidents[n-1]
}

func (t *timeline) sample(now int64, cause string) {
	if now < t.Last {
		*t = timeline{}
	}
	start := t.Last
	if start > 0 {
		end := min(now, start+100)
		for start < end {
			at := start - start%bucketSeconds
			if len(t.Buckets) == 0 || t.Buckets[len(t.Buckets)-1].At != at {
				t.Buckets = append(t.Buckets, availabilityBucket{At: at})
			}
			b := &t.Buckets[len(t.Buckets)-1]
			secs := min(end, at+bucketSeconds) - start
			b.Observed += secs
			if t.Failed {
				b.Failed += secs
			}
			start += secs
		}
	}
	for len(t.Buckets) > 0 && t.Buckets[0].At+bucketSeconds <= now-weekSeconds {
		t.Buckets = t.Buckets[1:]
	}
	if open := t.open(); open != nil {
		if now-t.Last > 100 {
			open.End = t.Last + 100
			open.Result = "Дальше нет замеров"
		} else if cause == "" {
			open.End = now
			open.Result = "HTTPS восстановлен"
		}
	}
	if cause != "" && t.open() == nil {
		t.Incidents = append(t.Incidents, incident{Start: now, Cause: cause, Result: "Ожидаем ответ"})
	}
	for len(t.Incidents) > 64 || (len(t.Incidents) > 0 && t.Incidents[0].End > 0 && t.Incidents[0].End < now-weekSeconds) {
		t.Incidents = t.Incidents[1:]
	}
	t.Last = now
	t.Failed = cause != ""
}

func (t timeline) store() {
	if b, err := json.Marshal(t); err == nil {
		_ = atomicWrite(timelinePath, b)
	}
}
func readTimeline() timeline {
	var t timeline
	if st, err := os.Stat(timelinePath); err == nil && st.Size() < 128<<10 {
		_ = readJSON(timelinePath, &t)
	}
	return t
}

// Writers hold the cross-process probe-state lock. Keep error text out of
// the timeline: only fixed diagnostic labels are stored here.
func trackProbe(p ProbeState) {
	t := readTimeline()
	cause := ""
	if !p.OK {
		cause = "Нет ответа HTTPS через VPN"
	}
	t.sample(p.CheckedAt, cause)
	t.store()
}

func trackAction(cause, action string) {
	if time.Now().Year() < 2025 {
		return
	}
	release, err := tmpLock("/tmp/darkls-probe-state.lock")
	if err != nil {
		return
	}
	defer release()
	t := readTimeline()
	if open := t.open(); open != nil {
		if cause != "" {
			open.Cause = cause
		}
		if action != "" {
			open.Action = action
		}
		t.store()
	}
}

func (t timeline) series(now, step, points int64) []availabilityBucket {
	end := now - now%bucketSeconds + bucketSeconds
	start := end - step*points
	out := make([]availabilityBucket, points)
	for i := range out {
		out[i].At = start + int64(i)*step
	}
	for _, b := range t.Buckets {
		if b.At < start || b.At > now {
			continue
		}
		slot := &out[(b.At-start)/step]
		slot.Observed += b.Observed
		slot.Failed += b.Failed
	}
	return out
}

type stabilitySeries struct {
	Day       []availabilityBucket `json:"day"`
	Week      []availabilityBucket `json:"week"`
	Incidents []incident           `json:"incidents"`
}

func (s *Server) stabilityHistory() stabilitySeries {
	t := readTimeline()
	now := time.Now().Unix()
	if t.Last > 0 && now >= t.Last {
		if now-t.Last > 100 || !t.Failed {
			t.sample(now, "")
		} else {
			t.sample(now, "Нет ответа HTTPS через VPN")
		}
	} else {
		t = timeline{}
	}
	return stabilitySeries{Day: t.series(now, 3600, 24), Week: t.series(now, 6*3600, 28), Incidents: t.Incidents}
}
