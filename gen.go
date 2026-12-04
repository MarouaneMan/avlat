package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
)

func cmdGen(args []string) error {
	fs := flag.NewFlagSet("gen", flag.ExitOnError)
	out := fs.String("o", "avlat-test.webm", "output file")
	events := fs.Int("events", NumEvents, "number of flash+beep events (one per second); e.g. 300 for a 5 min video")
	w := fs.Int("w", 1280, "width")
	h := fs.Int("h", 720, "height")
	fs.Parse(args)
	return genVideo(*out, *events, *w, *h)
}

// genVideo writes the test video: green frames, a full-frame pink flash (FlashFrames frames) and a
// BeepHz beep (BeepMs) starting at exactly the same time, once per period. Everything is keyed on
// frame index / sample index, so events are frame- and sample-exact. WebM, VP9 + Opus.
func genVideo(out string, events, w, h int) error {
	first := FirstEventMs * VideoFPS / 1000 // first event frame
	period := PeriodMs * VideoFPS / 1000    // frames per period
	sFirst := FirstEventMs * SampleRate / 1000
	sPeriod := PeriodMs * SampleRate / 1000
	sBeep := BeepMs * SampleRate / 1000
	dur := fmt.Sprintf("%.3f", float64(FirstEventMs+events*PeriodMs)/1000)

	vf := fmt.Sprintf("color=c=0x00FF00:s=%dx%d:r=%d:d=%s,"+
		"drawbox=x=0:y=0:w=iw:h=ih:t=fill:c=0xFF00FF:enable='gte(n,%d)*lt(mod(n-%d,%d),%d)',"+
		"drawtext=text='%%{eif\\:floor((n+%d-%d)/%d)\\:d}':x=20:y=20:fontsize=48:fontcolor=black:box=1:boxcolor=white",
		w, h, VideoFPS, dur, first, first, period, FlashFrames, period, first, period)
	af := fmt.Sprintf("aevalsrc=exprs='sin(2*PI*%d*t)*0.5*gte(n,%d)*lt(mod(n-%d,%d),%d)':s=%d:d=%s",
		BeepHz, sFirst, sFirst, sPeriod, sBeep, SampleRate, dur)

	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "warning", "-y",
		"-f", "lavfi", "-i", vf,
		"-f", "lavfi", "-i", af,
		"-c:v", "libvpx-vp9", "-pix_fmt", "yuv420p", "-crf", "30", "-b:v", "0",
		"-deadline", "good", "-cpu-used", "4", "-row-mt", "1",
		"-c:a", "libopus", "-b:a", "128k",
		"-shortest", out)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg: %w", err)
	}
	fmt.Fprintf(os.Stderr, "wrote %s (%d events, every %d ms, first at %d ms)\n", out, events, PeriodMs, FirstEventMs)
	return nil
}
