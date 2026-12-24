// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/fclesio/simtap/internal/files"
	"github.com/fclesio/simtap/internal/netscope"
	"github.com/fclesio/simtap/internal/output"
	"github.com/fclesio/simtap/internal/record"
	"github.com/fclesio/simtap/internal/stats"
	"github.com/fclesio/simtap/internal/ui"
)

// meter measures loss, jitter, bandwidth and round trip.
type meter struct {
	Datagrams, Bytes, Records, Lost, Bad, Pings int
	jitter, rtt                                 []float64
	last                                        map[[2]uint32][3]int64 // (run, src) → seq, arrival, mono
}

// newMeter makes an empty network meter.
//
// The meter keeps the last record of each run and source to measure gaps and jitter.
//
// Returns:
//   - *meter: a meter with all counters at zero.
func newMeter() *meter { return &meter{last: map[[2]uint32][3]int64{}} }

// record counts one complete record and measures loss and jitter.
//
// A gap in a source's sequence counts as lost records. For memory sources (a
// steady stream) the jitter is the difference between the arrival interval and
// the interval SimTap stamped; REST records arrive in bursts and are left out.
//
// Parameters:
//   - r (*record.Record): the record received.
//   - arrival (int64): when it arrived, in Unix nanoseconds.
//
// Side effects: updates the meter's counters.
func (m *meter) record(r *record.Record, arrival int64) {
	m.Records++
	k := [2]uint32{r.RunID, uint32(r.Source)}
	if p, ok := m.last[k]; ok {
		gap := uint32(r.Seq) - uint32(p[0])
		if gap > 1 && gap < 1_000_000 {
			m.Lost += int(gap - 1)
		}
		if r.Source < 10 { // memory is a steady stream; the REST comes in bursts
			m.jitter = append(m.jitter, math.Abs(float64((arrival-p[1])-(int64(r.MonoNs)-p[2])))/1e6)
		}
	}
	m.last[k] = [3]int64{int64(r.Seq), arrival, int64(r.MonoNs)}
}

// snapshot returns the meter's numbers.
//
// Percentiles of jitter and round trip are nil when nothing was measured.
//
// Returns:
//   - map[string]any: datagrams, bytes, records, lost and bad counts, jitter and RTT percentiles, pings and pongs.
func (m *meter) snapshot() map[string]any {
	return map[string]any{"datagrams": m.Datagrams, "bytes": m.Bytes, "records": m.Records,
		"lost_records": m.Lost, "bad_datagrams": m.Bad,
		"jitter_ms_p50": stats.PctPtr(m.jitter, 50, 2), "jitter_ms_p95": stats.PctPtr(m.jitter, 95, 2),
		"rtt_ms_p50": stats.PctPtr(m.rtt, 50, 2), "rtt_ms_p95": stats.PctPtr(m.rtt, 95, 2),
		"pings": m.Pings, "pongs": len(m.rtt)}
}

// cmdListen receives SimTap's UDP on this computer, records it and measures the network.
//
// It writes the same file a recording would, reassembles fragments, pings the
// sender to measure the round trip, and prints loss, jitter, bandwidth and RTT
// every 5 s, then a summary.json.
//
// Parameters:
//   - args ([]string): --port, --bind, --out, --seconds.
//
// Returns:
//   - int: 0 on success, 1 when the folder or the port cannot be used, 2 on a usage error.
//
// Side effects: listens on a UDP port, sends pings to the sender, writes a
// recording and summary.json.
//
// Example:
//
//	simtap listen --seconds 1800
func cmdListen(args []string) int {
	fs := flag.NewFlagSet("listen", flag.ContinueOnError)
	port := fs.Int("port", output.Port, "UDP port")
	bind := fs.String("bind", "0.0.0.0", "address to listen on")
	outDir := fs.String("out", "", "the recording folder (default: Documents/SimTap/recordings/listen_<date>)")
	seconds := fs.Float64("seconds", 0, "stop after N seconds (tests)")
	if fs.Parse(args) != nil {
		return 2
	}
	dir := *outDir
	if dir == "" {
		dir = filepath.Join(ui.RecordingsDir(), "listen_"+time.Now().Format("20060102-150405"))
	}
	files.Allow(dir)
	if err := files.MkdirAll(dir); err != nil {
		ui.Err(err.Error())
		return 1
	}
	sink, err := output.NewFileSink(filepath.Join(dir, "capture.simtap"))
	if err != nil {
		ui.Err(err.Error())
		return 1
	}
	conn, err := netscope.ListenUDP(fmt.Sprintf("%s:%d", *bind, *port))
	if err != nil {
		ui.Err(err.Error())
		return 1
	}
	conn.SetReadBuffer(8 << 20)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	var reasm record.Reassembler
	total, win := newMeter(), newMeter()
	var peer *net.UDPAddr
	t0 := time.Now()
	nextReport, nextPing := t0.Add(5*time.Second), t0
	ui.Say(fmt.Sprintf("listening on UDP %s:%d · recording in %s · Ctrl+C to stop", *bind, *port, dir))
	buf := make([]byte, 65535)
loop:
	for {
		select {
		case <-sig:
			break loop
		default:
		}
		now := time.Now()
		if *seconds > 0 && now.Sub(t0).Seconds() >= *seconds {
			break
		}
		conn.SetReadDeadline(now.Add(100 * time.Millisecond))
		n, from, err := conn.ReadFromUDP(buf)
		arrival := time.Now().UnixNano()
		sec := time.Since(t0).Seconds()
		if err == nil {
			d := buf[:n]
			if n == record.PingSize && string(d[:4]) == string(record.Pong) {
				rtt := float64(arrival-int64(binary.LittleEndian.Uint64(d[4:]))) / 1e6
				total.rtt, win.rtt = append(total.rtt, rtt), append(win.rtt, rtt)
			} else {
				total.Datagrams++
				win.Datagrams++
				total.Bytes += n
				win.Bytes += n
				if f, ok := record.Parse(d); !ok {
					total.Bad++
					win.Bad++
				} else {
					if peer == nil || peer.String() != from.String() {
						peer = from
						ui.Say(fmt.Sprintf("SimTap at %s (run %08x)", from, f.Rec.RunID))
					}
					if r := reasm.Add(f, sec); r != nil {
						sink.Write(r)
						total.record(r, arrival)
						win.record(r, arrival)
					}
				}
			}
		}
		reasm.Expire(sec)
		if peer != nil && !now.Before(nextPing) {
			p := make([]byte, record.PingSize)
			copy(p, record.Ping)
			binary.LittleEndian.PutUint64(p[4:], uint64(time.Now().UnixNano()))
			netscope.WriteTo(conn, p, peer)
			total.Pings++
			win.Pings++
			nextPing = now.Add(500 * time.Millisecond)
		}
		if !now.Before(nextReport) {
			w := win.snapshot()
			ui.Say(fmt.Sprintf("%s rec %d · dgram %d · %.0f kbit/s · lost %d (+%d incomplete) · jitter p50/p95 %s/%s ms · RTT p50/p95 %s/%s ms",
				now.Format("15:04:05"), win.Records, win.Datagrams, float64(win.Bytes)*8/1000/5, win.Lost, reasm.Dropped,
				fp(w["jitter_ms_p50"].(*float64)), fp(w["jitter_ms_p95"].(*float64)), fp(w["rtt_ms_p50"].(*float64)), fp(w["rtt_ms_p95"].(*float64))))
			last := win.last
			win = newMeter()
			win.last = last
			nextReport = nextReport.Add(5 * time.Second)
		}
	}
	sink.Close()
	conn.Close()
	s := total.snapshot()
	s["incomplete_dropped"] = reasm.Dropped
	secs := time.Since(t0).Seconds()
	s["seconds"] = stats.Round(secs, 1)
	s["kbit_s"] = stats.Round(float64(total.Bytes)*8/1000/math.Max(secs, 1e-6), 1)
	b, _ := json.MarshalIndent(s, "", "  ")
	files.WriteFile(filepath.Join(dir, "summary.json"), b)
	ui.Say("final: " + string(b))
	return 0
}
