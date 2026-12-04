package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// decodeAudio decodes the first audio stream of path to mono float32 PCM at sr Hz.
// start is the file-clock time (-copyts, same clock as decodeVideo) of sample 0, taken from the
// first decoded frame, i.e. after codec delay (e.g. Opus pre-skip) is removed.
func decodeAudio(path string, sr int) (x []float32, start float64, err error) {
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "info", "-nostats", "-copyts", "-i", path,
		"-map", "0:a:0", "-af", "ashowinfo", "-ac", "1", "-ar", fmt.Sprint(sr), "-f", "f32le", "-")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, 0, fmt.Errorf("ffmpeg audio decode: %w: %s", err, lastLines(errb.String(), 5))
	}
	m := ptsRe.FindStringSubmatch(errb.String()) // first ashowinfo line = first frame
	if m == nil {
		return nil, 0, fmt.Errorf("no audio timestamp from ffmpeg")
	}
	start, _ = strconv.ParseFloat(m[1], 64)
	b := out.Bytes()
	x = make([]float32, len(b)/4)
	for i := range x {
		x[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return x, start, nil
}

func lastLines(s string, n int) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	return strings.Join(l[max(0, len(l)-n):], "\n")
}

// Beep is one detected tone burst.
type Beep struct {
	Onset float64 // seconds from sample 0, sub-sample precision
	Level float64 // plateau amplitude of the tone (linear)
}

// beepParams controls detection; defaults come from the stimulus.
type beepParams struct {
	SR        int
	Freq      float64 // tone frequency, Hz
	DetectMs  float64 // long window: matched filter for detection (= beep length)
	MinGapMs  float64 // two detections closer than this are one beep
	NoiseMult float64 // threshold >= NoiseMult × noise floor
	PeakFrac  float64 // threshold >= PeakFrac × strongest beep
}

func defaultBeepParams(sr int) beepParams {
	return beepParams{SR: sr, Freq: BeepHz, DetectMs: BeepMs,
		MinGapMs: 500, NoiseMult: 6, PeakFrac: 0.3}
}

// detectBeeps finds tone bursts at p.Freq.
//
// Method (lock-in / matched filter): multiply the signal by a cos and a sin at Freq, average
// over a window, magnitude = amount of Freq in that window. Other frequencies average out.
// The window is the beep length (matched filter): it finds the beeps reliably, and its
// rising flank is a straight line that crosses 50 % of the peak exactly at the onset.
func detectBeeps(x []float32, p beepParams) []Beep {
	n := len(x)
	if n == 0 {
		return nil
	}
	// Prefix sums of the demodulated I/Q signals (float64 to keep precision over long files).
	ci := make([]float64, n+1)
	cq := make([]float64, n+1)
	w := 2 * math.Pi * p.Freq / float64(p.SR)
	for i, v := range x {
		s, c := math.Sincos(w * float64(i))
		ci[i+1] = ci[i] + float64(v)*c
		cq[i+1] = cq[i] + float64(v)*s
	}
	// mag returns the tone amplitude over samples [a, b).
	mag := func(a, b int) float64 {
		a, b = max(a, 0), min(b, n)
		if b <= a {
			return 0
		}
		i, q := ci[b]-ci[a], cq[b]-cq[a]
		return 2 * math.Hypot(i, q) / float64(b-a)
	}

	wl := int(math.Round(p.DetectMs * float64(p.SR) / 1000))
	gap := int(p.MinGapMs * float64(p.SR) / 1000)

	// Long-window envelope, centered.
	env := make([]float64, n)
	for i := range env {
		env[i] = mag(i-wl/2, i-wl/2+wl)
	}
	// Threshold from noise floor (median: beeps are a small fraction of the time) and peak.
	sorted := slices.Clone(env)
	slices.Sort(sorted)
	noise, peak := sorted[n/2], sorted[n-1]
	thr := max(p.NoiseMult*noise, p.PeakFrac*peak)

	// Regions above threshold → one beep each (merge regions closer than gap).
	type region struct{ a, b, pk int }
	var regs []region
	for i := 0; i < n; i++ {
		if env[i] <= thr {
			continue
		}
		j := i
		for j < n && env[j] > thr {
			j++
		}
		pk := i
		for k := i; k < j; k++ {
			if env[k] > env[pk] {
				pk = k
			}
		}
		if len(regs) > 0 && i-regs[len(regs)-1].b < gap {
			r := &regs[len(regs)-1]
			r.b = j
			if env[pk] > env[r.pk] {
				r.pk = pk
			}
		} else {
			regs = append(regs, region{i, j, pk})
		}
		i = j
	}

	// Timing. The centered long window at index i covers [i-wl/2, i-wl/2+wl). On a beep of
	// length wl starting at sample s, env rises linearly from 0 (i = s-wl/2) to the peak
	// (i = s+wl/2) and is exactly half the peak at i = s. A least-squares line through the
	// 20–80 % part of that rising flank, solved for 50 %, gives the onset with noise averaged out.
	var beeps []Beep
	for _, r := range regs {
		pk := env[r.pk]
		lo, hi := 0.2*pk, 0.8*pk
		var sx, sy, sxx, sxy, m float64
		k := r.pk
		for k > 0 && env[k] > lo && r.pk-k < 2*wl {
			if env[k] < hi {
				fx, fy := float64(k), env[k]
				sx, sy, sxx, sxy, m = sx+fx, sy+fy, sxx+fx*fx, sxy+fx*fy, m+1
			}
			k--
		}
		if m < 3 || env[k] > lo {
			continue // no clean rising edge: skip rather than guess
		}
		den := m*sxx - sx*sx
		slope := (m*sxy - sx*sy) / den
		icept := (sy - slope*sx) / m
		if slope <= 0 {
			continue
		}
		t := (0.5*pk - icept) / slope / float64(p.SR)
		beeps = append(beeps, Beep{Onset: t, Level: pk})
	}
	return beeps
}
