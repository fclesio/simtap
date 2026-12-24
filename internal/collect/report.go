// SPDX-License-Identifier: Apache-2.0

package collect

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/fclesio/simtap/internal/output"
	"github.com/fclesio/simtap/internal/record"
	"github.com/fclesio/simtap/internal/sources"
	"github.com/fclesio/simtap/internal/stats"
)

// report builds the STATS record: the last 5 s, or the whole run when final.
type report struct {
	st         *stats.Stats
	out        *output.Output
	udp        *output.UDPSink
	t0, tLast  time.Time
	cpu0, cpuL time.Duration
	prevFrames map[uint8]int
	prevPolls  map[uint8]int
	prevTicks  int
}

// newReport starts the STATS report of a run.
//
// It remembers the start time and CPU so later reports cover the last window
// and the final one the whole run.
//
// Parameters:
//   - st (*stats.Stats): the shared counters.
//   - out (*output.Output): the output queue (records, drops, stored bytes).
//   - udp (*output.UDPSink): the UDP sink (datagrams, errors, pongs).
//
// Returns:
//   - *report: the report builder.
func newReport(st *stats.Stats, out *output.Output, udp *output.UDPSink) *report {
	now, c := time.Now(), cpuTime()
	return &report{st: st, out: out, udp: udp, t0: now, tLast: now, cpu0: c, cpuL: c,
		prevFrames: map[uint8]int{}, prevPolls: map[uint8]int{}}
}

type shmStats struct {
	State       string   `json:"state"`
	MapBytes    int      `json:"map_bytes"`
	Frames      int      `json:"frames"`
	Hz          float64  `json:"hz"`
	Torn        int      `json:"torn"`
	RawBytes    int64    `json:"raw_bytes"`
	StoredBytes int64    `json:"stored_bytes"`
	PollsHz     *float64 `json:"polls_hz,omitempty"`
	ChangedPct  *float64 `json:"changed_pct,omitempty"`
}

type restStats struct {
	Calls     int      `json:"calls"`
	Errors    int      `json:"errors"`
	MsP50     *float64 `json:"ms_p50"`
	MsP95     *float64 `json:"ms_p95"`
	MsMax     *float64 `json:"ms_max"`
	RepeatPct float64  `json:"repeat_pct"`
}

// Stats is one STATS record.
type Stats struct {
	TS             float64              `json:"t_s"`
	Final          bool                 `json:"final"`
	Shm            map[string]shmStats  `json:"shm"`
	Loop           map[string]float64   `json:"loop"`
	Rest           map[string]restStats `json:"rest"`
	RestLateRounds int                  `json:"rest_late_rounds"`
	Output         map[string]int64     `json:"output"`
	CPUPct         float64              `json:"cpu_pct"`
}

// build makes one STATS record.
//
// Per memory source: state, map size, frames, rate, torn frames, raw and stored
// bytes, and for whole maps how many reads found a new frame. Per REST source:
// calls, errors, timing percentiles and repeated bodies. Plus the loop rate and
// lag, the output counters and the CPU use. A final report covers the whole run;
// otherwise the window since the last report.
//
// Parameters:
//   - final (bool): true for the end-of-run report.
//
// Returns:
//   - Stats: the record's content.
//
// Side effects: a non-final report moves the window forward.
func (r *report) build(final bool) Stats {
	now, cpu := time.Now(), cpuTime()
	span := now.Sub(r.tLast).Seconds()
	if final {
		span = now.Sub(r.t0).Seconds()
	}
	if span <= 0 {
		span = 1e-6
	}
	st := r.st
	st.Mu.Lock()
	frames, torn, raw, state, sizes, polls := copyI(st.Frames), copyI(st.Torn), copyI64(st.RawBytes), copyS(st.State), copyI(st.MapSize), copyI(st.Polls)
	restMs := map[uint8][]float64{}
	for k, v := range st.RestMs {
		restMs[k] = append([]float64(nil), v...)
	}
	calls, errs, reps := copyI(st.RestCalls), copyI(st.RestErrors), copyI(st.RestRepeats)
	late, ticks, maxLag := st.RestLateRounds, st.LoopTicks, st.LoopMaxLagMs
	st.Mu.Unlock()
	c := r.out.Counters()

	shm := map[string]shmStats{}
	for _, s := range sources.All() {
		n := frames[s.ID]
		dn := n
		if !final {
			dn = n - r.prevFrames[s.ID]
		}
		e := shmStats{State: state[s.ID], MapBytes: sizes[s.ID], Frames: n, Hz: stats.Round(float64(dn)/span, 1),
			Torn: torn[s.ID], RawBytes: raw[s.ID], StoredBytes: c.Stored[s.ID]}
		if s.Kind == sources.KindWhole && polls[s.ID] > 0 {
			p := polls[s.ID]
			if !final {
				p -= r.prevPolls[s.ID]
			}
			ph := stats.Round(float64(p)/span, 1)
			cp := stats.Round(100*float64(dn)/float64(max(1, p)), 1)
			e.PollsHz, e.ChangedPct = &ph, &cp
		}
		shm[record.SourceName(s.ID)] = e
	}
	rs := map[string]restStats{}
	for id, n := range calls {
		name := record.SourceName(id)
		if id == record.SrcRESTExtra {
			name = "extra (all)"
		}
		m := restMs[id]
		var mx *float64
		if len(m) > 0 {
			v := m[0]
			for _, x := range m {
				v = max(v, x)
			}
			v = stats.Round(v, 1)
			mx = &v
		}
		rs[name] = restStats{Calls: n, Errors: errs[id], MsP50: stats.PctPtr(m, 50, 1), MsP95: stats.PctPtr(m, 95, 1),
			MsMax: mx, RepeatPct: stats.Round(100*float64(reps[id])/float64(max(1, n-1)), 1)}
	}
	dt := ticks
	if !final {
		dt -= r.prevTicks
	}
	cpuSpan := cpu - r.cpuL
	if final {
		cpuSpan = cpu - r.cpu0
	}
	out := Stats{TS: stats.Round(now.Sub(r.t0).Seconds(), 1), Final: final, Shm: shm,
		Loop: map[string]float64{"hz": stats.Round(float64(dt)/span, 1), "max_lag_ms": stats.Round(maxLag, 2)},
		Rest: rs, RestLateRounds: late,
		Output: map[string]int64{"records": int64(c.Records), "dropped": int64(c.Dropped), "sink_errors": int64(c.SinkErrors),
			"udp_datagrams": r.udp.Datagrams.Load(), "udp_errors": r.udp.Errors.Load(), "pongs": r.udp.Pongs.Load()},
		CPUPct: stats.Round(100*cpuSpan.Seconds()/span, 1)}
	if !final {
		r.tLast, r.cpuL, r.prevFrames, r.prevPolls, r.prevTicks = now, cpu, frames, polls, ticks
	}
	return out
}

// line puts a STATS record in one log line.
//
// Memory sources are sorted by name, the REST shows its worst p95, and drops appear only when there were some.
//
// Example: "LMU_Data 36.0Hz (72% new) · REST p95 18ms · loop 199.8Hz lag 0.40ms · cpu 1.2% · rec 1200 udp 8000".
//
// Parameters:
//   - s (Stats): the report.
//
// Returns:
//   - string: the line.
func line(s Stats) string {
	var parts []string
	names := make([]string, 0, len(s.Shm))
	for n := range s.Shm {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		v := s.Shm[n]
		if v.Frames == 0 {
			continue
		}
		p := fmt.Sprintf("%s %.1fHz", n, v.Hz)
		if v.ChangedPct != nil {
			p += fmt.Sprintf(" (%.0f%% new)", *v.ChangedPct)
		}
		if v.Torn > 0 {
			p += fmt.Sprintf(" torn %d", v.Torn)
		}
		parts = append(parts, p)
	}
	var p95 float64
	for _, v := range s.Rest {
		if v.MsP95 != nil {
			p95 = max(p95, *v.MsP95)
		}
	}
	if len(s.Rest) > 0 {
		parts = append(parts, fmt.Sprintf("REST p95 %.0fms", p95))
	} else {
		parts = append(parts, "REST -")
	}
	parts = append(parts, fmt.Sprintf("loop %.1fHz lag %.2fms", s.Loop["hz"], s.Loop["max_lag_ms"]),
		fmt.Sprintf("cpu %.1f%%", s.CPUPct))
	o := fmt.Sprintf("rec %d", s.Output["records"])
	if s.Output["udp_datagrams"] > 0 {
		o += fmt.Sprintf(" udp %d", s.Output["udp_datagrams"])
	}
	if s.Output["dropped"] > 0 {
		o += fmt.Sprintf(" DROP %d", s.Output["dropped"])
	}
	return strings.Join(append(parts, o), " · ")
}

// copyI copies a map of counters.
//
// The copy is taken under the stats lock and read without it.
//
// Parameters:
//   - m (map[uint8]int): the map.
//
// Returns:
//   - map[uint8]int: a copy.
func copyI(m map[uint8]int) map[uint8]int {
	out := make(map[uint8]int, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// copyI64 copies a map of byte counters.
//
// The copy is taken under the stats lock and read without it.
//
// Parameters:
//   - m (map[uint8]int64): the map.
//
// Returns:
//   - map[uint8]int64: a copy.
func copyI64(m map[uint8]int64) map[uint8]int64 {
	out := make(map[uint8]int64, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// copyS copies a map of source states.
//
// The copy is taken under the stats lock and read without it.
//
// Parameters:
//   - m (map[uint8]string): the map.
//
// Returns:
//   - map[uint8]string: a copy.
func copyS(m map[uint8]string) map[uint8]string {
	out := make(map[uint8]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
