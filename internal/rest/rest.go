// SPDX-License-Identifier: Apache-2.0

// Package rest polls the LMU local REST API: GET only, on 127.0.0.1, light
// while the driver is on track (the API runs on the game's thread).
package rest

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fclesio/simtap/internal/netscope"
	"github.com/fclesio/simtap/internal/record"
	"github.com/fclesio/simtap/internal/sources"
	"github.com/fclesio/simtap/internal/stats"
)

const (
	timeout   = 500 * time.Millisecond
	period    = time.Second
	retryDown = 2 * time.Second
	pauseWait = 5 * time.Second
	maxBody   = 32 << 20
)

// backoff of an extra that did not answer, by consecutive failures (the last repeats).
var backoff = []time.Duration{10 * time.Second, 30 * time.Second, 60 * time.Second, 120 * time.Second, 300 * time.Second}

const (
	sessionInfo = "/rest/watch/sessionInfo"
	swagger     = "/swagger-schema.json"
)

// Result is one GET as it is recorded.
type Result struct {
	Status *int    `json:"status"`
	Ms     float64 `json:"ms"`
	Bytes  int     `json:"bytes"`
	Body   *string `json:"body"`
	Error  string  `json:"error,omitempty"`
	Path   string  `json:"path,omitempty"`
}

// Get does one GET and never fails.
//
// Errors and non-2xx statuses go into the result, which is recorded as it is.
// Bodies over 32 MB are cut; invalid UTF-8 is replaced.
//
// Parameters:
//   - c (*http.Client): the client (netscope.LoopbackHTTP).
//   - url (string): the full URL.
//
// Returns:
//   - Result: status (nil when nothing answered), time in ms, size, body and error.
//
// Side effects: one HTTP request to this PC.
//
// Example:
//
//	r := rest.Get(netscope.LoopbackHTTP(time.Second), "http://127.0.0.1:6397/rest/watch/standings")
func Get(c *http.Client, url string) Result {
	t0 := time.Now()
	var res Result
	resp, err := c.Get(url)
	if err != nil {
		res.Error = err.Error()
	} else {
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		resp.Body.Close()
		st := resp.StatusCode
		res.Status = &st
		if st < 200 || st >= 300 {
			res.Error = fmt.Sprintf("HTTP %d", st)
		}
		if rerr == nil || len(raw) > 0 {
			body := string(raw)
			if !utf8.ValidString(body) {
				body = strings.ToValidUTF8(body, "�")
			}
			res.Body, res.Bytes = &body, len(raw)
		}
	}
	res.Ms = stats.Round(float64(time.Since(t0).Microseconds())/1000, 2)
	return res
}

// ok reports a 2xx answer.
//
// A missing status (the API did not answer) is not ok.
//
// Parameters:
//   - r (Result): the result.
//
// Returns:
//   - bool: true for a status from 200 to 299.
func ok(r Result) bool { return r.Status != nil && *r.Status >= 200 && *r.Status < 300 }

// IsDriving tells from GetGameState that the driver is in the car.
//
// In the car, in control, the vehicle loaded and not watching a replay.
//
// Parameters:
//   - body (*string): the GetGameState body, or nil.
//
// Returns:
//   - bool: true while driving.
func IsDriving(body *string) bool {
	if body == nil {
		return false
	}
	var g map[string]any
	if json.Unmarshal([]byte(*body), &g) != nil {
		return false
	}
	replay, _ := g["isReplayActive"].(bool)
	return g["MultiStintState"] == "DRIVING" && g["inControlOfVehicle"] == true &&
		g["playerVehicleLoaded"] == true && !replay
}

type sessionKey struct {
	session, track string
	clock          float64
	hasClock       bool
}

// readSession reads the session, track and clock from sessionInfo.
//
// The clock is optional; without it a restart cannot be detected from the clock.
//
// Parameters:
//   - body (*string): the sessionInfo body, or nil.
//
// Returns:
//   - *sessionKey: the key, or nil when the body has no session.
func readSession(body *string) *sessionKey {
	if body == nil {
		return nil
	}
	var g map[string]any
	if json.Unmarshal([]byte(*body), &g) != nil || g["session"] == nil {
		return nil
	}
	k := &sessionKey{session: fmt.Sprint(g["session"]), track: fmt.Sprint(g["trackName"])}
	if v, ok := g["currentEventTime"].(float64); ok {
		k.clock, k.hasClock = v, true
	}
	return k
}

// newSession reports a new session.
//
// Another session or track, or the session clock went back (a restart).
//
// Parameters:
//   - prev (*sessionKey): the last session, or nil.
//   - cur (*sessionKey): the current one, or nil.
//
// Returns:
//   - bool: true for a new session; false when either is unknown.
func newSession(prev, cur *sessionKey) bool {
	if prev == nil || cur == nil {
		return false
	}
	if prev.session != cur.session || prev.track != cur.track {
		return true
	}
	return prev.hasClock && cur.hasClock && cur.clock < prev.clock-5
}

// Sink receives records.
type Sink interface{ PutJSON(source uint8, v any) }

// Poller polls the REST once a second.
type Poller struct {
	Base  string
	Full  bool        // the full rate while driving too (slows the game)
	Pause func() bool // another game is live and LMU is not
	out   Sink
	st    *stats.Stats
	log   func(string)
	http  *http.Client
	stop  chan struct{}
	done  chan struct{}

	state   string
	driving bool
	slow    map[string]bool
	once    map[string]bool
	session *sessionKey
	round   int
	dropped map[string]drop
}

type drop struct {
	fails int
	until time.Time
}

// New makes a REST poller.
//
// No request is made until Start.
//
// Parameters:
//   - base (string): the REST address, http://127.0.0.1:6397.
//   - out (Sink): where records go.
//   - st (*stats.Stats): the shared counters.
//   - log (func(string)): the component's log.
//
// Returns:
//   - *Poller: the poller, not started.
//
// Example:
//
//	p := rest.New("http://127.0.0.1:6397", out, st, log)
//	p.Start()
//	defer p.Stop()
func New(base string, out Sink, st *stats.Stats, log func(string)) *Poller {
	return &Poller{Base: strings.TrimRight(base, "/"), out: out, st: st, log: log,
		http: netscope.LoopbackHTTP(timeout), stop: make(chan struct{}), done: make(chan struct{}),
		slow: map[string]bool{}, once: map[string]bool{}, dropped: map[string]drop{}}
}

// Start polls in the background, one round per second.
//
// The first round starts at once.
//
// Side effects: starts a goroutine that sends GETs to this PC.
func (p *Poller) Start() { go p.run() }

// Stop ends the polling, waiting up to 3 s for the round in progress.
//
// A request in flight finishes within its own timeout.
//
// Side effects: stops the goroutine.
func (p *Poller) Stop() {
	close(p.stop)
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
	}
}

// setState records a change of the REST state (live, waiting, paused).
//
// Only a change is recorded; the same state twice does nothing.
//
// Parameters:
//   - state (string): the new state.
//   - detail (string): why, or "".
//
// Side effects: updates stats, sends a STATUS record, logs.
func (p *Poller) setState(state, detail string) {
	if state == p.state {
		return
	}
	p.state = state
	p.st.SetState(record.SrcRESTStandings, state)
	p.out.PutJSON(record.SrcStatus, map[string]any{"source": "rest", "name": p.Base, "state": state, "detail": detail})
	msg := fmt.Sprintf("[REST %s] %s", p.Base, state)
	if detail != "" {
		msg += " — " + detail
	}
	p.log(msg)
}

// call does one GET and records it.
//
// The body hash feeds the count of repeated answers in STATS.
//
// Parameters:
//   - id (uint8): the source id.
//   - path (string): the route.
//
// Returns:
//   - Result: the result.
//
// Side effects: one HTTP request, one record, stats updated.
func (p *Poller) call(id uint8, path string) Result {
	res := Get(p.http, p.Base+path)
	res.Path = path
	var h *[16]byte
	if res.Body != nil {
		sum := sha256.Sum256([]byte(*res.Body))
		var k [16]byte
		copy(k[:], sum[:16])
		h = &k
	}
	p.st.RestCall(id, res.Ms, ok(res), h, path, float64(time.Now().UnixNano())/1e9)
	p.out.PutJSON(id, res)
	return res
}

// waiting reports a route still in its pause after it did not answer.
//
// A route that did not answer waits 10 s to 5 min before the next try.
//
// Parameters:
//   - path (string): the route.
//
// Returns:
//   - bool: true while the route waits.
func (p *Poller) waiting(path string) bool {
	d, ok := p.dropped[path]
	return ok && time.Now().Before(d.until)
}

// every is a route's rate in this round.
//
// Out of the car every route keeps its rate. While driving (the API runs on the
// game's thread) only the routes a receiver reads often keep a short rate, the
// rest go to 30 s, and off-track or slow routes wait for the driver to leave the
// car. --rest-full keeps the full rate.
//
// Parameters:
//   - path (string): the route.
//   - every (int): its normal rate in rounds (0 = once per session).
//
// Returns:
//   - int: the rate for this round, or -1 to skip the route.
func (p *Poller) every(path string, every int) int {
	if p.Full || !p.driving {
		return every
	}
	if sources.OffTrack[path] || p.slow[path] {
		return -1
	}
	if e, ok := sources.DrivingEvery[path]; ok {
		return e
	}
	if every == 0 {
		return 0
	}
	return max(every, sources.DrivingSlowS)
}

// sleep waits, or returns early on Stop.
//
// Used between rounds so Stop is not delayed.
//
// Parameters:
//   - d (time.Duration): how long.
//
// Returns:
//   - bool: false when the poller is stopping.
func (p *Poller) sleep(d time.Duration) bool {
	select {
	case <-p.stop:
		return false
	case <-time.After(d):
		return true
	}
}

// stopped reports whether Stop was called.
//
// Checked between requests, so a round ends early on Stop.
//
// Returns:
//   - bool: true when stopping.
func (p *Poller) stopped() bool {
	select {
	case <-p.stop:
		return true
	default:
		return false
	}
}

// run is the polling loop.
//
// Each round calls the routes due. Extras run only inside a session (outside one
// they can lock the API); a route that does not answer waits longer each time
// (10 s to 5 min); routes called once are called again in a new session. While
// another game is live the loop pauses. With no answer at all it retries every 2 s.
//
// Side effects: GETs to this PC, records, stats and logs.
func (p *Poller) run() {
	defer close(p.done)
	next := time.Now()
	for !p.stopped() {
		if p.Pause != nil && p.Pause() {
			p.setState("paused", "another game is live: the LMU REST is not called")
			p.driving = false
			if !p.sleep(pauseWait) {
				return
			}
			next = time.Now()
			continue
		}
		answered, inSession, driving := false, false, false
		for _, e := range sources.Endpoints {
			if p.stopped() {
				return
			}
			every := p.every(e.Path, e.Every)
			if every < 0 || (every == 0 && p.once[e.Path]) || (every > 1 && p.round%every != 0) {
				continue
			}
			if e.ID == record.SrcRESTExtra && (!inSession || p.waiting(e.Path)) {
				continue // out of a session the extras lock the REST and can crash the game
			}
			if e.ID == record.SrcRESTSwagger && p.waiting(e.Path) {
				continue
			}
			if sources.DrivingOnly[e.Path] && !driving {
				continue
			}
			res := p.call(e.ID, e.Path)
			if p.driving && !p.Full && res.Ms > sources.SlowMs {
				if _, fixed := sources.DrivingEvery[e.Path]; !fixed {
					p.slow[e.Path] = true
					p.log(fmt.Sprintf("[REST] %s took %.0f ms while driving: only out of the car in this session", e.Path, res.Ms))
				}
			}
			if res.Status != nil {
				answered = true
				if every == 0 {
					p.once[e.Path] = true
				}
			}
			if e.Path == sessionInfo && res.Status != nil {
				cur := readSession(res.Body)
				if newSession(p.session, cur) {
					sw := p.once[swagger]
					p.once = map[string]bool{swagger: sw} // the catalogue is the game's, not the session's
					p.slow = map[string]bool{}
					p.log(fmt.Sprintf("[REST] new session (%s, %s): calling the once-per-session GETs again", cur.session, cur.track))
				}
				if cur != nil {
					p.session = cur
				}
			}
			switch {
			case e.ID == record.SrcRESTGameState:
				inSession = ok(res)
				driving = inSession && IsDriving(res.Body)
				p.driving = driving
			case res.Status == nil && (e.ID == record.SrcRESTExtra || (e.ID == record.SrcRESTSwagger && answered)):
				fails := p.dropped[e.Path].fails + 1
				wait := backoff[min(fails, len(backoff))-1]
				p.dropped[e.Path] = drop{fails, time.Now().Add(wait)}
				detail := fmt.Sprintf("%s did not answer (%s); again in %.0f s", e.Path, res.Error, wait.Seconds())
				p.out.PutJSON(record.SrcStatus, map[string]any{"source": "rest", "name": e.Path, "state": "dropped",
					"detail": detail, "retry_s": wait.Seconds()})
				p.log("[REST] " + detail)
				if e.ID == record.SrcRESTExtra {
					inSession = false // do not pile requests on a stuck REST
				}
			case e.ID == record.SrcRESTExtra && *res.Status >= 400 && *res.Status < 500:
				// the route answers but refuses (a co-op screen outside co-op, a strategy page that does
				// not apply): it runs on the game's thread, so it waits longer each time, like a silent one
				fails := p.dropped[e.Path].fails + 1
				wait := backoff[min(fails, len(backoff))-1]
				p.dropped[e.Path] = drop{fails, time.Now().Add(wait)}
				if fails == 1 {
					p.log(fmt.Sprintf("[REST] %s answers HTTP %d; again in %.0f s, then less and less often", e.Path, *res.Status, wait.Seconds()))
				}
			case e.ID == record.SrcRESTExtra || e.ID == record.SrcRESTSwagger:
				if _, was := p.dropped[e.Path]; was {
					delete(p.dropped, e.Path)
					p.out.PutJSON(record.SrcStatus, map[string]any{"source": "rest", "name": e.Path, "state": "live",
						"detail": e.Path + " is back"})
					p.log("[REST] " + e.Path + " is back")
				}
			}
		}
		if answered {
			p.setState("live", "")
			p.round++
			next = next.Add(period)
		} else {
			p.setState("waiting", "the REST does not answer (game closed?)")
			p.once = map[string]bool{}
			delete(p.dropped, swagger)
			next = time.Now().Add(retryDown)
		}
		if d := time.Until(next); d > 0 {
			if !p.sleep(d) {
				return
			}
		} else {
			p.st.Mu.Lock()
			p.st.RestLateRounds++
			p.st.Mu.Unlock()
			next = time.Now()
		}
	}
}
