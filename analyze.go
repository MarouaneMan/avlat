package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// probeInfo is what analyze needs from ffprobe.
type probeInfo struct {
	VideoCodec, AudioCodec string
	FPS                    float64
	W, H                   int
	HasAudio, HasVideo     bool
	Duration               float64
}

func probe(path string) (probeInfo, error) {
	out, err := exec.Command("ffprobe", "-v", "error", "-show_entries",
		"stream=codec_type,codec_name,avg_frame_rate,width,height:format=duration", "-of", "json", path).Output()
	if err != nil {
		return probeInfo{}, fmt.Errorf("ffprobe %s: %w", path, err)
	}
	var j struct {
		Streams []struct {
			CodecType    string `json:"codec_type"`
			CodecName    string `json:"codec_name"`
			AvgFrameRate string `json:"avg_frame_rate"`
			Width        int    `json:"width"`
			Height       int    `json:"height"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &j); err != nil {
		return probeInfo{}, err
	}
	var pi probeInfo
	pi.Duration, _ = strconv.ParseFloat(j.Format.Duration, 64)
	for _, s := range j.Streams {
		switch s.CodecType {
		case "video":
			if pi.HasVideo {
				continue
			}
			pi.HasVideo, pi.VideoCodec, pi.W, pi.H = true, s.CodecName, s.Width, s.Height
			if a, b, ok := strings.Cut(s.AvgFrameRate, "/"); ok {
				n, _ := strconv.ParseFloat(a, 64)
				d, _ := strconv.ParseFloat(b, 64)
				if d > 0 {
					pi.FPS = n / d
				}
			}
		case "audio":
			if !pi.HasAudio {
				pi.HasAudio, pi.AudioCodec = true, s.CodecName
			}
		}
	}
	return pi, nil
}

// Event is one flash paired (or not) with a beep.
type Event struct {
	N       int     // 1-based flash number
	Flash   float64 // s
	Beep    float64 // s, NaN if unpaired
	DeltaMs float64 // beep − flash − calibration, ms; NaN if unpaired
	Peak    float64 // flash pink fraction peak
	Level   float64 // beep level
}

// pairEvents matches each flash with the first unused beep in [flash+lo, flash+hi].
func pairEvents(flashes []Flash, beeps []Beep, loMs, hiMs, calibMs float64) (ev []Event, unpairedBeeps []Beep) {
	used := make([]bool, len(beeps))
	for i, f := range flashes {
		e := Event{N: i + 1, Flash: f.Onset, Beep: math.NaN(), DeltaMs: math.NaN(), Peak: f.Peak}
		for j, b := range beeps {
			d := (b.Onset - f.Onset) * 1000
			if !used[j] && d >= loMs && d <= hiMs {
				used[j] = true
				e.Beep, e.DeltaMs, e.Level = b.Onset, d-calibMs, b.Level
				break
			}
		}
		ev = append(ev, e)
	}
	for j, b := range beeps {
		if !used[j] {
			unpairedBeeps = append(unpairedBeeps, b)
		}
	}
	return ev, unpairedBeeps
}

// Stats summarises the paired deltas.
type Stats struct {
	N                                     int
	Median, Mean, Std, Min, Max, P10, P90 float64 // ms
	SlopeMsPerMin                         float64 // drift of the delta over the run
}

func stats(ev []Event) Stats {
	var d, t []float64
	for _, e := range ev {
		if !math.IsNaN(e.DeltaMs) {
			d, t = append(d, e.DeltaMs), append(t, e.Flash)
		}
	}
	s := Stats{N: len(d)}
	if s.N == 0 {
		return s
	}
	sorted := slices.Clone(d)
	slices.Sort(sorted)
	q := func(p float64) float64 { return sorted[int(math.Round(p*float64(s.N-1)))] }
	s.Min, s.Max, s.P10, s.P90 = sorted[0], sorted[s.N-1], q(0.1), q(0.9)
	if s.N%2 == 1 {
		s.Median = sorted[s.N/2]
	} else {
		s.Median = (sorted[s.N/2-1] + sorted[s.N/2]) / 2
	}
	for _, v := range d {
		s.Mean += v
	}
	s.Mean /= float64(s.N)
	for _, v := range d {
		s.Std += (v - s.Mean) * (v - s.Mean)
	}
	if s.N > 1 {
		s.Std = math.Sqrt(s.Std / float64(s.N-1))
	}
	// Least-squares slope of delta vs time.
	if s.N > 2 {
		var mt float64
		for _, v := range t {
			mt += v
		}
		mt /= float64(s.N)
		var num, den float64
		for i := range d {
			num += (t[i] - mt) * (d[i] - s.Mean)
			den += (t[i] - mt) * (t[i] - mt)
		}
		if den > 0 {
			s.SlopeMsPerMin = num / den * 60
		}
	}
	return s
}

// medianInterval returns the median gap between consecutive times (s), or 0.
func medianInterval(ts []float64) float64 {
	if len(ts) < 2 {
		return 0
	}
	var g []float64
	for i := 1; i < len(ts); i++ {
		g = append(g, ts[i]-ts[i-1])
	}
	slices.Sort(g)
	return g[len(g)/2]
}

// Analysis is the full result of one file.
type Analysis struct {
	File          string
	Probe         probeInfo
	AudioStart    float64
	Beeps         []Beep
	Flash         FlashResult
	Events        []Event
	UnpairedBeeps []Beep
	CalibMs       float64
	Stats         Stats
	Warnings      []string
}

type analyzeOpts struct {
	PeakFrac, NoiseMult float64 // beep detection thresholds (0 = defaults)
	CalibMs             float64
	LoMs                float64
	HiMs                float64
	Force               bool
	Progress            func(string)
}

func analyzeFile(path string, o analyzeOpts) (*Analysis, error) {
	logf := func(f string, a ...any) {
		if o.Progress != nil {
			o.Progress(fmt.Sprintf(f, a...))
		}
	}
	a := &Analysis{File: path, CalibMs: o.CalibMs}
	pi, err := probe(path)
	if err != nil {
		return nil, err
	}
	a.Probe = pi
	if !pi.HasVideo || !pi.HasAudio {
		return nil, fmt.Errorf("%s: need both a video and an audio stream", path)
	}
	logf("%s: %s %dx%d %.2f fps, audio %s, %.1f s", filepath.Base(path), pi.VideoCodec, pi.W, pi.H, pi.FPS, pi.AudioCodec, pi.Duration)
	if pi.FPS < 200 {
		a.Warnings = append(a.Warnings, fmt.Sprintf("video is %.1f fps, not 240: timing precision is %.1f ms per frame "+
			"(fine for self-tests; for recordings use a phone's 240 fps slow-motion original)", pi.FPS, 1000/pi.FPS))
	}

	// Decode audio and video in parallel (two ffmpeg processes).
	type audioRes struct {
		x     []float32
		start float64
		err   error
	}
	ach := make(chan audioRes, 1)
	go func() {
		x, st, err := decodeAudio(path, SampleRate)
		ach <- audioRes{x, st, err}
	}()
	logf("decoding video (downscaled to %dx%d) and audio…", anaW, anaH)
	var derr error
	fr, ferr := detectFlashes(decodeVideo(path, &derr), defaultFlashParams())
	ar := <-ach
	if derr != nil {
		return nil, derr
	}
	if ferr != nil {
		return nil, ferr
	}
	if ar.err != nil {
		return nil, ar.err
	}
	a.Flash, a.AudioStart = fr, ar.start
	bp := defaultBeepParams(SampleRate)
	if o.PeakFrac > 0 {
		bp.PeakFrac = o.PeakFrac
	}
	if o.NoiseMult > 0 {
		bp.NoiseMult = o.NoiseMult
	}
	a.Beeps = detectBeeps(ar.x, bp)
	for i := range a.Beeps {
		a.Beeps[i].Onset += ar.start
	}
	if fr.Skipped > 0 {
		a.Warnings = append(a.Warnings, fmt.Sprintf("green area appeared only after %.1f s; earlier frames ignored", fr.Skipped))
	}
	logf("found %d flashes, %d beeps; flash area %d px (box %d,%d–%d,%d of %dx%d)",
		len(fr.Flashes), len(a.Beeps), fr.Area.Pixels, fr.Area.X0, fr.Area.Y0, fr.Area.X1, fr.Area.Y1, anaW, anaH)

	// A retimed (slowed-down) export stretches the timeline: the 1 s period would not be 1 s.
	period := float64(PeriodMs) / 1000
	var ft, bt []float64
	for _, f := range fr.Flashes {
		ft = append(ft, f.Onset)
	}
	for _, b := range a.Beeps {
		bt = append(bt, b.Onset)
	}
	for _, c := range []struct {
		name string
		ts   []float64
	}{{"flashes", ft}, {"beeps", bt}} {
		mi := medianInterval(c.ts)
		if mi > 0 && math.Abs(mi-period) > 0.1*period {
			msg := fmt.Sprintf("%s are %.3f s apart, expected %.3f s: the file's timeline is stretched "+
				"(slowed-down export?) or this is not an avlat recording", c.name, mi, period)
			if !o.Force {
				return nil, errors.New(msg + " (use -force to analyze anyway)")
			}
			a.Warnings = append(a.Warnings, msg)
		}
	}

	a.Events, a.UnpairedBeeps = pairEvents(fr.Flashes, a.Beeps, o.LoMs, o.HiMs, o.CalibMs)
	a.Stats = stats(a.Events)
	if n := len(fr.Flashes) - a.Stats.N; n > 0 {
		a.Warnings = append(a.Warnings, fmt.Sprintf("%d flash(es) without a beep in [%+.0f, %+.0f] ms", n, o.LoMs, o.HiMs))
	}
	if n := len(a.UnpairedBeeps); n > 0 {
		a.Warnings = append(a.Warnings, fmt.Sprintf("%d beep(s) without a flash", n))
	}
	return a, nil
}

func cmdAnalyze(args []string) error {
	fs := flag.NewFlagSet("analyze", flag.ExitOnError)
	outDir := fs.String("out", "", "output directory (default: results/<file name without extension>)")
	calib := fs.Float64("calib-ms", 0, "camera audio−video offset from 'avlat calib', subtracted from every delta")
	lo := fs.Float64("lo-ms", -200, "pairing window start (beep − flash)")
	hi := fs.Float64("hi-ms", 500, "pairing window end (beep − flash)")
	peakFrac := fs.Float64("peak-frac", 0.3, "beep threshold as a fraction of the loudest beep (lower it for quiet recordings)")
	noiseMult := fs.Float64("noise-mult", 6, "beep threshold as a multiple of the noise floor")
	force := fs.Bool("force", false, "analyze even if the timeline looks stretched")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: avlat analyze [flags] <recording>")
		fs.PrintDefaults()
	}
	fs.Parse(args)
	if fs.NArg() != 1 {
		fs.Usage()
		os.Exit(2)
	}
	path := fs.Arg(0)
	a, err := analyzeFile(path, analyzeOpts{CalibMs: *calib, LoMs: *lo, HiMs: *hi, Force: *force, PeakFrac: *peakFrac, NoiseMult: *noiseMult,
		Progress: func(s string) { fmt.Fprintln(os.Stderr, s) }})
	if err != nil {
		return err
	}
	dir := *outDir
	if dir == "" {
		base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		dir = filepath.Join("results", base)
	}
	if err := writeReport(a, dir); err != nil {
		return err
	}
	fmt.Print(summaryText(a))
	fmt.Fprintf(os.Stderr, "wrote %s/{summary.txt,events.csv,deltas.svg,trace.svg,area.png}\n", dir)
	return nil
}
