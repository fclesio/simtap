// SPDX-License-Identifier: Apache-2.0

package health

import (
	"strings"
	"testing"
	"time"

	"github.com/fclesio/simtap/internal/games"
	"github.com/fclesio/simtap/internal/stats"
)

// TestUpdate checks the health line of a live map.
//
// The first call only remembers; then the rate comes from the frames since the
// last call, the bandwidth shows only while sending, and a lost map leaves the line.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestUpdate(t *testing.T) {
	st := stats.New()
	h := New(st)
	m := games.ShownAll()[0]
	now := time.Unix(1000, 0)
	st.SetState(m.ID, "live")
	if line, warn := h.Update(now, Counters{}); line != "" || warn != "" {
		t.Fatalf("first call: %q %q", line, warn)
	}
	for i := 0; i < 100; i++ {
		st.Frame(m.ID, 1, false)
	}
	now = now.Add(2 * time.Second)
	if line, _ := h.Update(now, Counters{Sent: 240_000, Sending: true}); line != m.Name+" 50 Hz · network 120 kB/s" {
		t.Fatalf("sending: %q", line)
	}
	now = now.Add(time.Second)
	line, warn := h.Update(now, Counters{Sent: 240_000, Dropped: 3, SendErrors: 1})
	if line != m.Name+" 0 Hz" || !strings.Contains(warn, "3 records") {
		t.Fatalf("not sending, 3 dropped: %q %q", line, warn)
	}
	st.SetState(m.ID, "lost")
	if line, warn := h.Update(now.Add(time.Second), Counters{Dropped: 3, SendErrors: 1}); line != "" || warn != "" {
		t.Fatalf("nothing live and nothing new: %q %q", line, warn)
	}
}

// TestSendDiagnosis checks the likely cause shown when sending fails.
//
// Loopback, a self-given address and IPv6 alone are not a network.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestSendDiagnosis(t *testing.T) {
	alone, home := []string{"127.0.0.1", "169.254.3.4", "::1"}, []string{"127.0.0.1", "192.168.0.20"}
	for _, c := range []struct {
		ips      []string
		pinned   string
		answered bool
		want     string
	}{
		{nil, "", false, "not on a network"},
		{alone, "192.168.0.9", true, "not on a network"},
		{home, "", false, ""},
		{home, "192.168.0.9", true, ""},
		{home, "192.168.0.9", false, "192.168.0.9 does not answer"},
	} {
		got := SendDiagnosis(c.ips, c.pinned, c.answered)
		if !strings.Contains(got, c.want) || (c.want == "" && got != "") {
			t.Errorf("%+v: got %q", c, got)
		}
	}
}

// TestWarning checks which problem is told first.
//
// Lost records weigh more than network errors.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestWarning(t *testing.T) {
	if w := Warning(2, 5); !strings.Contains(w, "2 records were not saved") {
		t.Errorf("both: %q", w)
	}
	if w := Warning(0, 5); !strings.Contains(w, "same network") {
		t.Errorf("network only: %q", w)
	}
	if w := Warning(0, 0); w != "" {
		t.Errorf("all well: %q", w)
	}
}
