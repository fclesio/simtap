// SPDX-License-Identifier: Apache-2.0

// SimTap records Le Mans Ultimate and Automobilista 2 on the game PC and sends
// the raw data to a receiver on your network. It never touches the game.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/fclesio/simtap/internal/collect"
)

// Version is set at build time (-ldflags "-X main.Version=…").
var Version = "0.1.0"

const shortHelp = `SimTap %s: records Le Mans Ultimate or Automobilista 2 and sends it to a receiver.

usage: simtap [options]        record (or double-click simtap.exe)
       simtap doctor           check that everything is ready
       simtap report           a zip with the logs for whoever helps you
       simtap read FILE        summary of a recording (--extract DIR: every frame as a file)
       simtap listen           receive on this computer, record and measure the network
       simtap dictionary       the sources and records SimTap writes, as JSON

options:
  --receiver HOST    the computer that receives the data (default: find it on the network)
  --no-record        do not save a recording on this PC, only send
  --verbose          show the detailed log on screen
  --version          show the version
  --help-all         every option, including the technical ones
`

// main is the entry point of the simtap program.
//
// It runs the command line, keeps a double-clicked window open on Windows so the
// last lines can be read, and exits with the command's code.
//
// Side effects: reads os.Args, may wait for Enter, ends the process with os.Exit.
func main() {
	code := run(os.Args[1:])
	if len(os.Args) == 1 { // a double-click: keep the window open to read the last lines
		pauseIfOwnWindow()
	}
	os.Exit(code)
}

// run dispatches the command line to a command.
//
// With no command, or with options only, it records (collect). It also answers
// --help, --help-all and --version, and refuses an unknown command.
//
// Parameters:
//   - args ([]string): the arguments after the program name.
//
// Returns:
//   - int: the process exit code (0 success, 2 usage error, other values from the command).
//
// Example:
//
//	code := run([]string{"doctor"})
func run(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "-h", "--help", "help":
			fmt.Printf(shortHelp, Version)
			return 0
		case "--version", "version":
			fmt.Println("simtap " + Version)
			return 0
		case "--help-all":
			fmt.Printf(shortHelp, Version)
			fmt.Println("\ncollect (the default):")
			fs, _ := collectFlags(os.Stdout)
			fs.PrintDefaults()
			return 0
		case "collect":
			return cmdCollect(args[1:])
		case "doctor", "check":
			return cmdDoctor(args[1:])
		case "read":
			return cmdRead(args[1:])
		case "listen":
			return cmdListen(args[1:])
		case "dictionary":
			return cmdDictionary(args[1:])
		case "report":
			return cmdReport(args[1:])
		}
		if !strings.HasPrefix(args[0], "-") {
			fmt.Fprintf(os.Stderr, "unknown command %q; see simtap --help\n", args[0])
			return 2
		}
	}
	return cmdCollect(args)
}

// collectFlags declares the options of the collect command.
//
// The options start from collect.Defaults and are bound to the returned Options,
// so parsing the flag set fills them in.
//
// Parameters:
//   - w (io.Writer): where usage and parse errors are printed.
//
// Returns:
//   - *flag.FlagSet: the flag set, ready to parse.
//   - *collect.Options: the options the flag set fills.
func collectFlags(w io.Writer) (*flag.FlagSet, *collect.Options) {
	o := collect.Defaults(Version)
	fs := flag.NewFlagSet("simtap", flag.ContinueOnError)
	fs.SetOutput(w)
	fs.StringVar(&o.Receiver, "receiver", "", "the receiver HOST[:PORT] (default: find it on the network)")
	fs.BoolVar(&o.NoRecord, "no-record", false, "do not save a recording, only send")
	fs.BoolVar(&o.Verbose, "verbose", false, "the detailed log on screen too")
	fs.StringVar(&o.Out, "out", "", "the recording folder (default: Documents/SimTap/recordings/<game>_<date>)")
	fs.Float64Var(&o.Hz, "hz", o.Hz, "memory loop rate")
	fs.Float64Var(&o.NativeHz, "native-hz", o.NativeHz, "cap of whole maps (LMU_Data, $pcars2$); 10 if Wi-Fi loses packets")
	fs.StringVar(&o.RestURL, "rest-url", o.RestURL, "the LMU REST (this PC only)")
	fs.StringVar(&o.WSURL, "ws-url", o.WSURL, "the LMU interface websocket (this PC only)")
	fs.BoolVar(&o.NoRest, "no-rest", false, "do not call the LMU REST")
	fs.BoolVar(&o.NoWS, "no-ws", false, "do not open the LMU websocket")
	fs.BoolVar(&o.RestFull, "rest-full", false, "the full REST rate while driving too (slows LMU)")
	fs.StringVar(&o.LMUDir, "lmu-dir", "", "the Le Mans Ultimate folder (default: found through Steam)")
	fs.BoolVar(&o.Fake, "fake", false, "fake memory sources (try it without the game)")
	fs.Float64Var(&o.Seconds, "seconds", 0, "stop after N seconds (tests)")
	fs.StringVar(&o.ForwardUDP, "forward-udp", "", "pass a game's UDP on unchanged: PORT=HOST:PORT[,HOST:PORT]")
	return fs, &o
}

// cmdCollect parses the collect options and runs a recording.
//
// It keeps the raw arguments for the START record (with the home folder hidden
// later by collect).
//
// Parameters:
//   - args ([]string): the collect options.
//
// Returns:
//   - int: the exit code of collect.Run, or 2 when the options do not parse.
//
// Side effects: reads the game, writes a recording and logs, sends on the network.
func cmdCollect(args []string) int {
	fs, o := collectFlags(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	o.Args = args
	return collect.Run(*o)
}
