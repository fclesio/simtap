// SPDX-License-Identifier: Apache-2.0

package sources

import (
	"strings"
	"testing"
)

// TestExcludedIsNeverCalled checks that no route SimTap promises to skip is in the list.
//
// Tokens, personal data and routes that act on the game stay out; a route with a
// parameter in its path is never called as it is.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestExcludedIsNeverCalled(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range Endpoints {
		if why, no := Excluded[e.Path]; no {
			t.Errorf("%s is called and excluded: %s", e.Path, why)
		}
		if !strings.HasPrefix(e.Path, "/") || strings.ContainsAny(e.Path, "{}*?") {
			t.Errorf("%s is not a plain path", e.Path)
		}
		if seen[e.Path] {
			t.Errorf("%s is listed twice", e.Path)
		}
		if e.Every < 0 {
			t.Errorf("%s: every %d", e.Path, e.Every)
		}
		seen[e.Path] = true
	}
	for path, why := range Excluded {
		if why == "" {
			t.Errorf("%s is excluded without a reason", path)
		}
	}
}

// TestDrivingRulesMatchRoutes checks that the driving rules name routes that exist.
//
// A typing mistake would silently call a route that freezes the game while driving.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestDrivingRulesMatchRoutes(t *testing.T) {
	known := map[string]bool{}
	for _, e := range Endpoints {
		known[e.Path] = true
	}
	for p := range DrivingOnly {
		if !known[p] || OffTrack[p] {
			t.Errorf("driving only: %s is unknown or also off track", p)
		}
	}
	for p, every := range DrivingEvery {
		if !known[p] || OffTrack[p] || every < 1 || every > DrivingSlowS {
			t.Errorf("while driving: %s every %d", p, every)
		}
	}
	for p := range OffTrack {
		if !known[p] {
			t.Errorf("off track: %s is unknown", p)
		}
	}
}

// TestMaps checks the table of shared-memory maps.
//
// Ids and names are unique, a cut stays inside the buffer's logic, and All gives
// a copy.
//
// Parameters:
//   - t (*testing.T): the test handle; failures are reported on it.
func TestMaps(t *testing.T) {
	all := All()
	if len(all) != len(LMU)+len(AMS2) {
		t.Fatalf("%d maps", len(all))
	}
	ids, names := map[uint8]bool{}, map[string]bool{}
	for _, m := range all {
		if ids[m.ID] || names[m.Mapping] || m.Mapping == "" || m.Game == "" {
			t.Errorf("%+v: repeated or empty", m)
		}
		ids[m.ID], names[m.Mapping] = true, true
		if m.Kind != KindVersioned && m.Kind != KindWhole {
			t.Errorf("%s: kind %q", m.Mapping, m.Kind)
		}
		if c := m.Trim; c != nil && (c.Stride <= 0 || c.NOffset+4 > c.Base) {
			t.Errorf("%s: cut %+v", m.Mapping, *c)
		}
	}
	all[0].Mapping = "changed"
	if LMU[0].Mapping == "changed" {
		t.Error("All shares the table")
	}
}
