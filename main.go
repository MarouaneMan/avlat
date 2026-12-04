// avlat: A/V latency measurement tool (stimulus generator, test page server, analyzer).
package main

import (
	"fmt"
	"os"
)

const usage = `usage: avlat <command> [flags]

commands:
  gen      write the test video to a file (e.g. to upload it to YouTube)
  serve    serve the test page on localhost (generates the test video on first use)
  analyze  measure audio−video delay in a recording (a phone's 240 fps slow-motion original)
  calib    measure the camera's own audio−video offset from a hand-clap recording
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "gen":
		err = cmdGen(os.Args[2:])
	case "serve":
		err = cmdServe(os.Args[2:])
	case "analyze":
		err = cmdAnalyze(os.Args[2:])
	case "calib":
		err = cmdCalib(os.Args[2:])
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "avlat:", err)
		os.Exit(1)
	}
}
