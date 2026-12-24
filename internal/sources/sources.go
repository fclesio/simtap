// SPDX-License-Identifier: Apache-2.0

// Package sources is the table of what SimTap reads from each game.
package sources

import "github.com/fclesio/simtap/internal/record"

// MaxVehicles bounds the vehicle count read from an rF2 plugin buffer.
const MaxVehicles = 128

// Trim cuts a buffer at the number of cars: base + n × stride, n read at NOffset.
type Trim struct {
	NOffset int
	Base    int
	Stride  int
}

// Kind of change detection.
const (
	KindVersioned = "versioned" // a version counter: begin before the write, end after
	KindWhole     = "whole"     // the whole map, compared with the last copy
)

// Shm is one shared-memory map.
type Shm struct {
	ID      uint8
	Mapping string
	Kind    string
	Trim    *Trim
	Game    string
}

// LMU maps. Provenance (docs/PROVENANCE.md): SimTap decodes nothing; it needs only
// the map names and six numbers to cut a buffer at the number of cars. They are
// facts of the mapped file (the 8-byte version block, the 4-byte hint, where the
// vehicle count is and the size of each vehicle), checked on real recordings.
var LMU = []Shm{
	{ID: record.SrcNative, Mapping: "LMU_Data", Kind: KindWhole, Game: "lmu"},
	// telemetry: begin, end, bytes hint, vehicle count at 12; vehicles of 1888 B from 16
	{ID: record.SrcRF2Telemetry, Mapping: "$rFactor2SMMP_Telemetry$", Kind: KindVersioned, Trim: &Trim{12, 16, 1888}, Game: "lmu"},
	// scoring: 12-byte preamble + 548-byte session info; vehicle count at 116; vehicles of 584 B from 560
	{ID: record.SrcRF2Scoring, Mapping: "$rFactor2SMMP_Scoring$", Kind: KindVersioned, Trim: &Trim{116, 560, 584}, Game: "lmu"},
	{ID: record.SrcRF2Rules, Mapping: "$rFactor2SMMP_Rules$", Kind: KindVersioned, Game: "lmu"},
	{ID: record.SrcRF2Extended, Mapping: "$rFactor2SMMP_Extended$", Kind: KindVersioned, Game: "lmu"},
	{ID: record.SrcRF2Weather, Mapping: "$rFactor2SMMP_Weather$", Kind: KindVersioned, Game: "lmu"},
	{ID: record.SrcRF2PitInfo, Mapping: "$rFactor2SMMP_PitInfo$", Kind: KindVersioned, Game: "lmu"},
}

// AMS2 maps (Options → System → Shared Memory = Project CARS 2): the whole map, raw.
var AMS2 = []Shm{
	{ID: record.SrcAMS2Shm, Mapping: "$pcars2$", Kind: KindWhole, Game: "ams2"},
}

// All lists every map of every game, in loop order.
//
// A new slice each time, so callers may change it.
//
// Returns:
//   - []Shm: LMU's maps, then AMS2's.
func All() []Shm { return append(append([]Shm{}, LMU...), AMS2...) }

// Endpoint is one GET of the LMU local REST API: every N one-second rounds (0 = once).
type Endpoint struct {
	ID    uint8
	Path  string
	Every int
}

// DrivingOnly paths are called only with the driver in the car: outside it they
// lock the REST and the game can crash.
var DrivingOnly = map[string]bool{"/rest/garage/getVehicleCondition": true}

// DrivingEvery: while driving the REST runs on the game's thread, so only what a
// receiver reads often is called at these rates; everything else every DrivingSlowS.
var DrivingEvery = map[string]int{
	"/rest/watch/standings":                 2,
	"/rest/sessions/GetGameState":           1, // opens the round: without it the extras do not run
	"/rest/strategy/usage":                  2,
	"/rest/garage/UIScreen/RepairAndRefuel": 2,
	"/rest/garage/getVehicleCondition":      2,
	"/rest/watch/getIncidentsList/0":        2,
	"/rest/garage/getPlayerGarageData":      5,
	"/rest/strategy/pitstop-estimate":       5,
	"/rest/garage/UIScreen/TireManagement":  5,
	"/rest/sessions/weather":                5,
	"/rest/watch/sessionInfo":               5,
}

// DrivingSlowS is the rate of every other GET while driving.
const DrivingSlowS = 30

// OffTrack paths are called only out of the car (each one froze the game ~0.6 s while driving).
var OffTrack = map[string]bool{"/rest/race/car": true, "/rest/sessions/getAllVehicles": true, "/swagger-schema.json": true}

// SlowMs: a GET slower than this while driving waits for the driver to leave the car.
const SlowMs = 300.0

// Endpoints of the LMU REST, every read-only GET of the game's catalogue except Excluded.
var Endpoints = []Endpoint{
	{record.SrcRESTStandings, "/rest/watch/standings", 1},
	{record.SrcRESTStrategy, "/rest/strategy/usage", 1},
	{record.SrcRESTGameState, "/rest/sessions/GetGameState", 1},
	{record.SrcRESTGarage, "/rest/garage/getPlayerGarageData", 1},
	{record.SrcRESTSwagger, "/swagger-schema.json", 0},
	// car state, damage, repair, tyres, brakes, pit (1 s)
	{record.SrcRESTExtra, "/rest/garage/UIScreen/RepairAndRefuel", 1},
	{record.SrcRESTExtra, "/rest/garage/getVehicleCondition", 1}, // driving only
	{record.SrcRESTExtra, "/rest/garage/tireinfo", 1},
	{record.SrcRESTExtra, "/rest/garage/brakeinfo", 1},
	{record.SrcRESTExtra, "/rest/strategy/pitstop-estimate", 1},
	{record.SrcRESTExtra, "/rest/hud", 1},
	{record.SrcRESTExtra, "/rest/race/car", 1},
	{record.SrcRESTExtra, "/rest/watch/getIncidentsList/0", 2},
	// pit, strategy, weather, session (5 s)
	{record.SrcRESTExtra, "/rest/garage/PitMenu/receivePitMenu", 5},
	{record.SrcRESTExtra, "/rest/garage/UIScreen/TireManagement", 5},
	{record.SrcRESTExtra, "/rest/garage/UIScreen/PitCarReview", 5},
	{record.SrcRESTExtra, "/rest/strategy/overall", 5},
	{record.SrcRESTExtra, "/rest/sessions/weather", 5},
	{record.SrcRESTExtra, "/rest/watch/sessionInfo", 5},
	// summaries and setup (30 s)
	{record.SrcRESTExtra, "/rest/garage/summary", 30},
	{record.SrcRESTExtra, "/rest/garage/UIScreen/CarSetupOverview", 30},
	{record.SrcRESTExtra, "/rest/garage/UIScreen/SessionSetup", 30},
	{record.SrcRESTExtra, "/rest/watch/standings/history", 30},
	{record.SrcRESTExtra, "/rest/sessions/opponents", 30},
	// the rest of the catalogue
	{record.SrcRESTExtra, "/rest/options/liveInputs", 1},
	{record.SrcRESTExtra, "/rest/watch/focus", 5},
	{record.SrcRESTExtra, "/rest/replay/isActive", 5},
	{record.SrcRESTExtra, "/rest/replay/CameraController/getCameraInfo", 5},
	{record.SrcRESTExtra, "/rest/sessions/restartStintAvailable", 5},
	{record.SrcRESTExtra, "/rest/race/getAllowedToStartRacing", 5},
	{record.SrcRESTExtra, "/rest/garage/UIScreen/CoopOverview", 5},
	{record.SrcRESTExtra, "/rest/garage/UIScreen/DriverHandOffStintEnd", 5},
	{record.SrcRESTExtra, "/rest/garage/UIScreen/DriverHandOffStintStart", 5},
	{record.SrcRESTExtra, "/rest/garage/isRefreshInProgress", 5},
	{record.SrcRESTExtra, "/rest/multiplayer/join/state", 5},
	{record.SrcRESTExtra, "/navigation/state", 5},
	{record.SrcRESTExtra, "/navigation/GetLoadingScreen", 5},
	{record.SrcRESTExtra, "/rest/race/track", 30},
	{record.SrcRESTExtra, "/rest/sessions/", 30},
	{record.SrcRESTExtra, "/rest/sessions/opponents/all", 30},
	{record.SrcRESTExtra, "/rest/sessions/amount", 30},
	{record.SrcRESTExtra, "/rest/multiplayer/teams", 30},
	{record.SrcRESTExtra, "/rest/garage/setup", 30},
	{record.SrcRESTExtra, "/rest/garage/showOnlyRelevantSetups", 30},
	{record.SrcRESTExtra, "/rest/watch/getBookmarkedTimestamps", 30},
	// once per session
	{record.SrcRESTExtra, "/rest/watch/trackmap", 0},
	{record.SrcRESTExtra, "/rest/sessions/GetSessionsInfoForEvent", 0},
	{record.SrcRESTExtra, "/rest/sessions/getAllVehicles", 0},
	{record.SrcRESTExtra, "/rest/sessions/getTracksAll", 0},
	{record.SrcRESTExtra, "/rest/sessions/getTracksInSeries", 0},
	{record.SrcRESTExtra, "/rest/options/settings", 0},
	{record.SrcRESTExtra, "/rest/options/display", 0},
	{record.SrcRESTExtra, "/rest/options/UIScreen/Controls", 0},
	{record.SrcRESTExtra, "/rest/options/getAllResolutions", 0},
	{record.SrcRESTExtra, "/rest/options/getLanguage", 0},
	{record.SrcRESTExtra, "/rest/options/occlusionCullingSupported", 0},
	{record.SrcRESTExtra, "/rest/profile/eacActive", 0},
	{record.SrcRESTExtra, "/rest/profile/firstRun", 0},
	{record.SrcRESTExtra, "/rest/profile/inDevMode", 0},
}

// Excluded GETs of the catalogue that SimTap never calls, and why.
var Excluded = map[string]string{
	// secrets or personal data
	"/rest/profile/getAuthSessionTicket":                  "Steam authentication ticket (a token)",
	"/rest/profile/":                                      "account profile: name, Steam ID",
	"/rest/profile/profileInfo/getProfileInfo":            "account profile",
	"/rest/multiplayer/steam/status":                      "Steam account state",
	"/rest/options/commandline":                           "game arguments: may hold a token or a user path",
	"/rest/chat/":                                         "other people's messages",
	"/rest/watch/replay/getReplayFolder":                  "local path with the Windows user name",
	"/rest/watch/replays":                                 "local replay files",
	"/rest/materialeditor/liveryeditor/getCustomSkinInfo": "liveries and local paths; not racing",
	"/rest/options/getAllSoundDevices":                    "hardware names (identify the machine)",
	"/rest/options/getAllHapticsDevices":                  "hardware names (identify the machine)",
	"/navigation/getReferrer":                             "UI origin: may hold a session URL",
	"/rest/sessions/SaveLoad/getSaveJSON":                 "the player's whole save",
	// GETs that act on the game (SimTap only reads)
	"/rest/options/resetVRView":         "recentres VR",
	"/rest/multiplayer/join":            "joins a server",
	"/rest/options/assign/changestatus": "changes the controls assignment state",
	// routes with a parameter
	"/rest/watch/play/{id}":                                 "parameter; and plays a replay",
	"/rest/race/car/{id}/image":                             "parameter",
	"/rest/race/track/{id}/trackmap":                        "parameter",
	"/rest/garage/setup/notes/(.*)":                         "parameter",
	"/rest/watch/getIncidentsList/{minTimeBetweenContacts}": "parameter (called fixed with 0)",
	"/rest/materialeditor/{materialGuid}":                   "parameter; livery editor",
	"/rest/materialeditor/{materialGuid}/{map}":             "parameter; livery editor",
	"/rest/materialeditor/download/{materialGuid}":          "parameter; livery editor",
	// known to freeze the game under some conditions
	"/rest/garage/Pitstop/getPitstopTimes": "can freeze the game",
	// not an endpoint
	"/webdata/.*": "files of the game's interface",
}
