package main

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func needFFmpeg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
}

// TestAnalyzeSelf: the generated file itself must measure ≈ 0 ms.
func TestAnalyzeSelf(t *testing.T) {
	needFFmpeg(t)
	f := filepath.Join(t.TempDir(), "t.webm")
	if err := cmdGen([]string{"-o", f, "-events", "8"}); err != nil {
		t.Fatal(err)
	}
	a, err := analyzeFile(f, analyzeOpts{LoMs: -200, HiMs: 500})
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + summaryText(a))
	if a.Stats.N != 8 || math.Abs(a.Stats.Median) > 2 || a.Stats.Std > 1 {
		t.Errorf("self-test: n=%d median=%.2f std=%.2f, want 8 / ≈0 / ≈0", a.Stats.N, a.Stats.Median, a.Stats.Std)
	}
	if err := writeReport(a, filepath.Join(t.TempDir(), "rep")); err != nil {
		t.Fatal(err)
	}
}

// TestAnalyzeFakePhone: the test video shrunk inside a grey "room", re-timed to 240 fps H.264 in a
// .mov, audio re-encoded to AAC 44.1 kHz and delayed by 150 ms → must measure 150 ms.
func TestAnalyzeFakePhone(t *testing.T) {
	needFFmpeg(t)
	if out, _ := exec.Command("ffmpeg", "-hide_banner", "-encoders").Output(); !strings.Contains(string(out), "libx264") {
		t.Skip("libx264 not available")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "t.webm")
	if err := cmdGen([]string{"-o", src, "-events", "8"}); err != nil {
		t.Fatal(err)
	}
	mov := filepath.Join(dir, "fake.mov")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-i", src, "-itsoffset", "0.150", "-i", src,
		"-map", "0:v", "-map", "1:a",
		"-vf", "scale=800:450,pad=1280:720:300:150:gray,fps=240",
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "23",
		"-c:a", "aac", "-ar", "44100", mov)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	a, err := analyzeFile(mov, analyzeOpts{LoMs: -200, HiMs: 500})
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + summaryText(a))
	// Expect ≈148.2: the fps filter snaps the flash onto the 240 fps grid (+1.3 ms video) and AAC in
	// a delayed MP4 track loses ~0.8 ms (both artifacts of this fake pipeline, checked separately).
	if a.Stats.N != 8 || math.Abs(a.Stats.Median-150) > 3 || a.Stats.Std > 2 {
		t.Errorf("fake phone: n=%d median=%.2f std=%.2f, want 8 / 150±3 / small", a.Stats.N, a.Stats.Median, a.Stats.Std)
	}
	if ar := a.Flash.Area; ar.X0 < 36 || ar.X1 > 138 || ar.Y0 < 18 || ar.Y1 > 75 {
		t.Errorf("area %+v should be the shrunk screen (≈ x 37–137, y 19–74)", ar)
	}
}

func TestPairEvents(t *testing.T) {
	fl := []Flash{{Onset: 1}, {Onset: 2}, {Onset: 3}}
	bp := []Beep{{Onset: 1.2}, {Onset: 2.9}, {Onset: 3.1}, {Onset: 3.25}}
	ev, un := pairEvents(fl, bp, -200, 500, 10)
	// flash 2 at 2.0: 2.9 is +900 ms → out of window; flash 3 takes 2.9 (−100 ms).
	if !(math.Abs(ev[0].DeltaMs-190) < 1e-6 && math.IsNaN(ev[1].DeltaMs) && math.Abs(ev[2].DeltaMs-(-110)) < 1e-6) {
		t.Errorf("unexpected pairing: %+v", ev)
	}
	if len(un) != 2 {
		t.Errorf("want 2 unpaired beeps, got %d", len(un))
	}
}
