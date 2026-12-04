package main

import (
	"math"
	"math/rand/v2"
	"os/exec"
	"path/filepath"
	"testing"
)

// synthFrames simulates a 240 fps phone recording: grey room, a green screen area (not centred),
// a small green distractor, pixel noise. Each flash scans top→bottom over scanMs (display scanout
// + rolling shutter); a row's state is sampled at the frame's mid-exposure. The true onset (50 %
// of rows pink) is flashStart + scanMs/2.
func synthFrames(rng *rand.Rand, fps, durS float64, starts []float64, scanMs float64) func(func(float64, []byte) bool) {
	const x0, x1, y0, y1 = 35, 145, 20, 82 // screen area
	green := [3]float64{70, 190, 80}       // camera-ish green
	pink := [3]float64{210, 70, 190}
	grey := [3]float64{120, 115, 110}
	return func(yield func(float64, []byte) bool) {
		f := make([]byte, anaW*anaH*3)
		n := int(durS * fps)
		for k := range n {
			pts := float64(k) / fps
			mid := pts + 0.5/fps
			for y := range anaH {
				// Is row y pink at mid-exposure? Flash lasts 50 ms, same scan on the way out.
				rowT := float64(y-y0) / float64(y1-y0) * scanMs / 1000
				isP := false
				for _, s := range starts {
					if mid >= s+rowT && mid < s+0.05+rowT {
						isP = true
					}
				}
				for x := range anaW {
					c := grey
					switch {
					case x >= x0 && x < x1 && y >= y0 && y < y1:
						c = green
						if isP {
							c = pink
						}
					case x >= 3 && x < 10 && y >= 3 && y < 10: // a green plant
						c = green
					}
					for ch := range 3 {
						v := c[ch] + 12*rng.NormFloat64()
						f[3*(y*anaW+x)+ch] = byte(max(0, min(255, math.Round(v))))
					}
				}
			}
			if !yield(pts, f) {
				return
			}
		}
	}
}

func checkFlashes(t *testing.T, got []Flash, want []float64, tolMs float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d flashes, want %d", len(got), len(want))
	}
	worst := 0.0
	for i := range want {
		e := (got[i].Onset - want[i]) * 1000
		worst = max(worst, math.Abs(e))
		if math.Abs(e) > tolMs {
			t.Errorf("flash %d: onset %.4f s, want %.4f s (error %.2f ms, peak %.2f)",
				i, got[i].Onset, want[i], e, got[i].Peak)
		}
	}
	t.Logf("%d flashes, worst error %.2f ms", len(got), worst)
}

func TestDetectFlashesSynthetic(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	var starts, want []float64
	for k := range 20 {
		s := 1 + float64(k) + rng.Float64()*0.3
		starts = append(starts, s)
		want = append(want, s+0.016/2) // 16 ms scan → 50 % point
	}
	res, err := detectFlashes(synthFrames(rng, 240, 22, starts, 16), defaultFlashParams())
	if err != nil {
		t.Fatal(err)
	}
	got, area := res.Flashes, res.Area
	if area.X0 < 35 || area.X1 >= 145 || area.Y0 < 20 || area.Y1 >= 82 {
		t.Errorf("area %+v is not the screen", area)
	}
	// Rows are discrete (62 rows over 16 ms ≈ 0.26 ms each); interpolation is between 4.2 ms frames.
	checkFlashes(t, got, want, 1.0)
}

func TestDetectFlashesNoScreen(t *testing.T) {
	grey := func(yield func(float64, []byte) bool) {
		f := make([]byte, anaW*anaH*3)
		for i := range f {
			f[i] = 128
		}
		for k := range 240 {
			if !yield(float64(k)/240, f) {
				return
			}
		}
	}
	if _, err := detectFlashes(grey, defaultFlashParams()); err == nil {
		t.Fatal("expected an error when there is no green area")
	}
}

// TestDetectFlashesGenerated runs on the real generated WebM (60 fps, VP9 round trip).
// The first pink frame is frame 60 + 60k; its timestamp is the onset.
func TestDetectFlashesGenerated(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	f := filepath.Join(t.TempDir(), "t.webm")
	if err := cmdGen([]string{"-o", f, "-events", "10"}); err != nil {
		t.Fatal(err)
	}
	var derr error
	var pts []float64
	frames := func(yield func(float64, []byte) bool) {
		for p, fr := range decodeVideo(f, &derr) {
			pts = append(pts, p)
			if !yield(p, fr) {
				return
			}
		}
	}
	res, err := detectFlashes(frames, defaultFlashParams())
	if err != nil {
		t.Fatal(err)
	}
	got := res.Flashes
	if derr != nil {
		t.Fatal(derr)
	}
	var want []float64
	for k := range 10 {
		want = append(want, pts[60+60*k])
	}
	checkFlashes(t, got, want, 0.5)
}
