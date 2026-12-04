package main

// Stimulus parameters, shared by the generated video, the HTML page and the analyzer.
const (
	NumEvents    = 30    // default flash+beep events per run (gen -events overrides)
	PeriodMs     = 1000  // one event every second
	FirstEventMs = 1000  // first event at t = 1 s (frames before it are all green)
	VideoFPS     = 60    // test video frame rate
	FlashFrames  = 3     // pink flash length in video frames (= 50 ms at 60 fps)
	FlashMs      = 50    // flash length in html mode
	BeepHz       = 1000  // beep tone frequency
	BeepMs       = 50    // beep length
	SampleRate   = 48000 // audio sample rate
	ColorGreen   = "#00FF00"
	ColorPink    = "#FF00FF"
)

// stimJSON is sent to the page so html mode uses the same timing.
type stimJSON struct {
	NumEvents, PeriodMs, FirstEventMs, FlashMs, BeepHz, BeepMs int
	Green, Pink                                                string
}

func stim() stimJSON {
	return stimJSON{NumEvents, PeriodMs, FirstEventMs, FlashMs, BeepHz, BeepMs, ColorGreen, ColorPink}
}
