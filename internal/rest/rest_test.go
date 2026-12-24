// SPDX-License-Identifier: Apache-2.0

package rest

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/fclesio/simtap/internal/stats"
)

// countSink drops what the poller records.
type countSink struct{}

// PutJSON drops a record.
//
// The test counts calls on the server side instead.
//
// Parameters:
//   - source (uint8): ignored.
//   - v (any): ignored.
func (countSink) PutJSON(source uint8, v any) {}

// TestRefusingRouteWaits checks that an extra route answering 4xx waits longer each time.
//
// Real races showed routes that always refuse (a co-op screen outside co-op
// answers 404) being called every round on the game's thread. Now the first
// refusal makes the route wait 10 s; the other routes keep their rate.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestRefusingRouteWaits(t *testing.T) {
	var mu sync.Mutex
	calls := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls[r.URL.Path]++
		mu.Unlock()
		switch r.URL.Path {
		case "/rest/garage/tireinfo":
			http.Error(w, "no", http.StatusNotFound)
		case "/rest/sessions/GetGameState":
			w.Write([]byte(`{"MultiStintState":"MONITOR_MENU"}`)) // in a session, not driving
		default:
			w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	p := New(srv.URL, countSink{}, stats.New(), func(string) {})
	p.Start()
	time.Sleep(2500 * time.Millisecond) // rounds at 0, 1 and 2 s
	p.Stop()
	mu.Lock()
	defer mu.Unlock()
	if calls["/rest/garage/tireinfo"] != 1 {
		t.Fatalf("a refusing route was called %d times in 3 rounds, want 1", calls["/rest/garage/tireinfo"])
	}
	if calls["/rest/garage/brakeinfo"] < 2 {
		t.Fatalf("an answering route was called %d times, want every round", calls["/rest/garage/brakeinfo"])
	}
}
