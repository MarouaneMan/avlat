package main

import (
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
)

func TestClapOnset(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 10))
	sr := SampleRate
	x := make([]float32, 3*sr)
	for i := range x {
		x[i] = float32(0.005 * rng.NormFloat64()) // room noise
	}
	on := 1.23456
	s0 := int(math.Ceil(on * float64(sr)))
	for i := s0; i < s0+sr/10; i++ { // clap: noise burst, fast decay
		d := float64(i-s0) / float64(sr)
		x[i] += float32(0.8 * math.Exp(-d/0.01) * rng.NormFloat64())
	}
	got, err := clapOnset(x, sr)
	if err != nil {
		t.Fatal(err)
	}
	if e := (got - on) * 1000; math.Abs(e) > 0.5 {
		t.Errorf("clap onset %.5f s, want %.5f s (error %.2f ms)", got, on, e)
	}
}

// Smoke test: contact sheet on the generated video (beeps stand in for the clap).
func TestCalibSheet(t *testing.T) {
	needFFmpeg(t)
	dir := t.TempDir()
	f := filepath.Join(dir, "t.webm")
	if err := cmdGen([]string{"-o", f, "-events", "3"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdCalib([]string{"-out", dir, f}); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(dir, "frames.png")); err != nil || st.Size() == 0 {
		t.Fatal("no contact sheet", err)
	}
	if err := cmdCalib([]string{"-frame-time", "1.0", f}); err != nil {
		t.Fatal(err)
	}
}
