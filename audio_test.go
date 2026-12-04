package main

import (
	"math"
	"math/rand/v2"
	"os/exec"
	"path/filepath"
	"testing"
)

// synth builds a signal with beeps starting at the given times (any sub-sample value),
// random phase, plus Gaussian noise, interfering tones and clicks.
func synth(rng *rand.Rand, sr int, durS float64, onsets []float64, beepAmp, noise float64,
	interf map[float64]float64, clicks int) []float32 {
	n := int(durS * float64(sr))
	x := make([]float64, n)
	for _, t0 := range onsets {
		ph := rng.Float64() * 2 * math.Pi
		a := int(math.Ceil(t0 * float64(sr)))
		b := int((t0 + BeepMs/1000.0) * float64(sr))
		for i := a; i < b && i < n; i++ {
			t := float64(i)/float64(sr) - t0
			x[i] += beepAmp * math.Sin(2*math.Pi*BeepHz*t+ph)
		}
	}
	for f, amp := range interf {
		ph := rng.Float64() * 2 * math.Pi
		for i := range x {
			x[i] += amp * math.Sin(2*math.Pi*f*float64(i)/float64(sr)+ph)
		}
	}
	for i := range x {
		x[i] += noise * rng.NormFloat64()
	}
	for range clicks {
		x[rng.IntN(n)] += 1.0
	}
	out := make([]float32, n)
	for i, v := range x {
		out[i] = float32(v)
	}
	return out
}

func checkBeeps(t *testing.T, got []Beep, want []float64, tolMs float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d beeps, want %d", len(got), len(want))
	}
	worst := 0.0
	for i := range want {
		e := (got[i].Onset - want[i]) * 1000
		worst = max(worst, math.Abs(e))
		if math.Abs(e) > tolMs {
			t.Errorf("beep %d: onset %.4f s, want %.4f s (error %.3f ms)", i, got[i].Onset, want[i], e)
		}
	}
	t.Logf("%d beeps, worst error %.3f ms", len(got), worst)
}

func TestDetectBeepsClean(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	var want []float64
	for k := range 20 {
		want = append(want, 1+float64(k)+rng.Float64()*0.3) // irregular, sub-sample times
	}
	x := synth(rng, SampleRate, 22, want, 0.5, 0, nil, 0)
	checkBeeps(t, detectBeeps(x, defaultBeepParams(SampleRate)), want, 0.1)
}

func TestDetectBeepsNoisyRoom(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	var want []float64
	for k := range 30 {
		want = append(want, 1.2+float64(k)+rng.Float64()*0.2)
	}
	// Beep 0.1, white noise 0.05 (SNR ~ 6 dB per sample), louder hum/voice-like tones and clicks.
	x := synth(rng, SampleRate, 32, want, 0.1, 0.05,
		map[float64]float64{100: 0.3, 440: 0.2, 1500: 0.2}, 50)
	// Harsh case: ~1 ms is the noise limit here (still 1/4 of a 240 fps frame).
	checkBeeps(t, detectBeeps(x, defaultBeepParams(SampleRate)), want, 1.5)
}

func TestDetectBeepsSilence(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	x := synth(rng, SampleRate, 5, nil, 0, 0.05, map[float64]float64{440: 0.3}, 10)
	if got := detectBeeps(x, defaultBeepParams(SampleRate)); len(got) > 0 {
		t.Errorf("%d false detections in pure noise", len(got))
	}
}

// TestDetectBeepsGenerated runs on the real generated WebM (Opus round trip).
func TestDetectBeepsGenerated(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	f := filepath.Join(t.TempDir(), "t.webm")
	if err := cmdGen([]string{"-o", f, "-events", "10"}); err != nil {
		t.Fatal(err)
	}
	x, start, err := decodeAudio(f, SampleRate)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("audio start %.4f s", start)
	got := detectBeeps(x, defaultBeepParams(SampleRate))
	for i := range got {
		got[i].Onset += start
	}
	var want []float64
	for k := range 10 {
		want = append(want, float64(FirstEventMs+k*PeriodMs)/1000)
	}
	checkBeeps(t, got, want, 0.5)
}
