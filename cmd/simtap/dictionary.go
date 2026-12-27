// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"os"
	"sort"

	"github.com/fclesio/simtap/internal/record"
	"github.com/fclesio/simtap/internal/sources"
	"github.com/fclesio/simtap/internal/ws"
)

var control = map[uint8]string{
	record.SrcStart:       "start of a run: versions, arguments (home folder as ~), game build",
	record.SrcStatus:      "state changes of a source (live, waiting, stale, dropped)",
	record.SrcStats:       "SimTap's health every 5 s: rates, loop lag, REST timings",
	record.SrcSDKFile:     "the official SDK header manifest (name, size, SHA-256; never its content) and plugin settings",
	record.SrcResultsFile: "the game's race results XML, raw",
}

// dictionary describes every record SimTap writes, for machines.
//
// SimTap decodes nothing, so this is the dictionary of sources and records: id,
// name, type, game, how a change is detected, how buffers are cut, the REST
// paths and their rates, the websocket, the control records and the REST routes
// never called with the reason.
//
// Returns:
//   - map[string]any: the dictionary, ready to print as JSON.
func dictionary() map[string]any {
	var srcs []map[string]any
	for _, s := range sources.All() {
		e := map[string]any{"id": s.ID, "name": record.SourceName(s.ID), "type": "shared_memory", "game": s.Game,
			"mapping": s.Mapping, "detect_change": map[string]string{sources.KindVersioned: "version counter", sources.KindWhole: "content comparison"}[s.Kind],
			"delta": "XOR with the previous frame of the same source, zlib; key frame every 1 s"}
		if s.Trim != nil {
			e["trim"] = map[string]int{"vehicles_count_at": s.Trim.NOffset, "vehicles_from": s.Trim.Base, "vehicle_size": s.Trim.Stride}
		}
		srcs = append(srcs, e)
	}
	rest := map[uint8][]map[string]any{}
	for _, e := range sources.Endpoints {
		var every any = e.Every
		if e.Every == 0 {
			every = "once"
		}
		rest[e.ID] = append(rest[e.ID], map[string]any{"path": e.Path, "every_s": every})
	}
	for id, paths := range rest {
		srcs = append(srcs, map[string]any{"id": id, "name": record.SourceName(id), "type": "rest", "game": "lmu",
			"base": "http://127.0.0.1:6397", "paths": paths})
	}
	srcs = append(srcs, map[string]any{"id": uint8(record.SrcWSUI), "name": record.SourceName(record.SrcWSUI), "type": "websocket",
		"game": "lmu", "url": ws.URL, "topic": "LiveStandings"})
	for id, what := range control {
		srcs = append(srcs, map[string]any{"id": id, "name": record.SourceName(id), "type": "control", "payload": "json", "what": what})
	}
	sort.Slice(srcs, func(a, b int) bool { return srcs[a]["id"].(uint8) < srcs[b]["id"].(uint8) })
	return map[string]any{"format": "STP1", "simtap": Version, "decoding": "none: raw bytes", "sources": srcs,
		"never_called": sources.Excluded}
}

// cmdDictionary prints the dictionary as JSON.
//
// It takes no options; any argument is ignored.
//
// Parameters:
//   - ([]string): ignored.
//
// Returns:
//   - int: always 0.
//
// Side effects: writes to standard output.
func cmdDictionary([]string) int {
	b, _ := json.MarshalIndent(dictionary(), "", "  ")
	os.Stdout.Write(append(b, '\n'))
	return 0
}
