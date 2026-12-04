package main

import (
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// clapOnset finds the loudest sharp sound: 1 ms envelope of |x|, onset = interpolated crossing of
// 20 % of the way from the noise floor to the peak, searching backwards from the peak.
func clapOnset(x []float32, sr int) (float64, error) {
	n := len(x)
	w := sr / 1000
	if n < 10*w {
		return 0, fmt.Errorf("audio too short")
	}
	c := make([]float64, n+1)
	for i, v := range x {
		c[i+1] = c[i] + math.Abs(float64(v))
	}
	env := make([]float64, n-w)
	for i := range env {
		env[i] = (c[i+w] - c[i]) / float64(w)
	}
	pk := 0
	for i, v := range env {
		if v > env[pk] {
			pk = i
		}
	}
	s := slices.Clone(env)
	slices.Sort(s)
	noise := s[len(s)/2]
	if env[pk] < 10*noise {
		return 0, fmt.Errorf("no clear clap: peak only %.1f× the noise floor", env[pk]/noise)
	}
	thr := noise + 0.2*(env[pk]-noise)
	k := pk
	for k > 0 && env[k-1] >= thr {
		k--
	}
	if k == 0 {
		return 0, fmt.Errorf("clap rising edge not found")
	}
	a, b := env[k-1], env[k]
	frac := (thr - a) / (b - a)
	// The trailing 1 ms box at index i covers [i, i+w): the sound starts at about its end.
	return (float64(k-1) + frac + float64(w)) / float64(sr), nil
}

func cmdCalib(args []string) error {
	fs := flag.NewFlagSet("calib", flag.ExitOnError)
	frameTime := fs.Float64("frame-time", math.NaN(), "timestamp (s, printed on the contact sheet) of the first frame where the hands touch")
	outDir := fs.String("out", "", "where to write the contact sheet (default: results/<file name>-calib)")
	fs.Usage = func() {
		fmt.Fprint(os.Stderr, `usage: avlat calib [flags] <clap recording>

Measures the camera's own audio−video offset from a hand clap filmed close to the phone (~30 cm).
Step 1: avlat calib clap.MOV               → finds the clap sound, writes a contact sheet of the
                                              frames around it, each labelled with its timestamp
Step 2: look at the sheet, pick the first frame where the hands touch, then
        avlat calib -frame-time T clap.MOV → prints the offset to pass as 'analyze -calib-ms'
`)
		fs.PrintDefaults()
	}
	fs.Parse(args)
	if fs.NArg() != 1 {
		fs.Usage()
		os.Exit(2)
	}
	path := fs.Arg(0)
	pi, err := probe(path)
	if err != nil {
		return err
	}
	x, start, err := decodeAudio(path, SampleRate)
	if err != nil {
		return err
	}
	on, err := clapOnset(x, SampleRate)
	if err != nil {
		return err
	}
	on += start
	fmt.Printf("clap sound onset: %.4f s (video %.1f fps)\n", on, pi.FPS)

	if !math.IsNaN(*frameTime) {
		// Same convention as analyze: a change first visible in frame k is dated at frame k's
		// timestamp (analyze's interpolation between frame mid-points gives exactly that for a step).
		vt := *frameTime
		off := (on - vt) * 1000
		fmt.Printf("contact frame %.4f s → camera offset = %.1f ms (audio − video)\n", *frameTime, off)
		fmt.Printf("use: avlat analyze -calib-ms %.1f <recording>\n", off)
		fmt.Println("(includes ~1 ms of sound travel per 34 cm between hands and microphone)")
		return nil
	}

	dir := *outDir
	if dir == "" {
		dir = filepath.Join("results", strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))+"-calib")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	sheet := filepath.Join(dir, "frames.png")
	// 36 frames: ~110 ms before to ~40 ms after the sound at 240 fps.
	a, b := on-0.110, on+0.040
	vf := fmt.Sprintf("select='between(t,%.4f,%.4f)',scale=400:-2,"+
		"drawtext=text='%%{pts\\:flt}':x=6:y=6:fontsize=22:fontcolor=yellow:box=1:boxcolor=black@0.7,"+
		"tile=6x6:padding=4:color=white", a, b)
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y", "-copyts", "-i", path,
		"-map", "0:v:0", "-vf", vf, "-fps_mode", "passthrough", "-frames:v", "1", "-update", "1", sheet)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg contact sheet: %w", err)
	}
	fmt.Printf("wrote %s: frames %.3f–%.3f s, timestamp in the corner of each.\n", sheet, a, b)
	fmt.Printf("Pick the first frame where the hands touch, then run:\n  avlat calib -frame-time <timestamp> %s\n", path)
	return nil
}
