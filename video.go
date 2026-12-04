package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"iter"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Analysis resolution: frames are downscaled (area average) before analysis. Timing precision
// comes from the frame rate, not the resolution; averaging also removes sensor noise / moiré.
const (
	anaW = 160
	anaH = 90
)

// Flash is one detected green→pink transition.
type Flash struct {
	Onset float64 // seconds (same clock as the file's timestamps)
	Peak  float64 // highest pink fraction of the area during this flash (0..1)
}

// FlashArea describes the detected flashing area (in analysis pixels).
type FlashArea struct {
	Pixels         int // interior pixels used
	X0, Y0, X1, Y1 int // bounding box
}

var ptsRe = regexp.MustCompile(`pts_time:\s*(-?[0-9.]+(?:e-?[0-9]+)?)`)

// decodeVideo streams the first video stream of path as anaW×anaH RGB frames with their
// timestamps (from ffmpeg's showinfo, so variable frame rates are handled).
// The yielded slice is reused: copy it to keep it.
func decodeVideo(path string, errp *error) iter.Seq2[float64, []byte] {
	return func(yield func(float64, []byte) bool) {
		cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "info", "-nostats", "-copyts", "-i", path,
			"-map", "0:v:0", "-an", "-sn", "-dn", "-fps_mode", "passthrough",
			"-vf", fmt.Sprintf("scale=%d:%d:flags=area,format=rgb24,showinfo", anaW, anaH),
			"-f", "rawvideo", "-")
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			*errp = err
			return
		}
		stderr, err := cmd.StderrPipe()
		if err != nil {
			*errp = err
			return
		}
		if err := cmd.Start(); err != nil {
			*errp = err
			return
		}
		ptsCh := make(chan float64, 1024)
		var errLines []string
		go func() {
			sc := bufio.NewScanner(stderr)
			sc.Buffer(make([]byte, 64*1024), 1024*1024)
			for sc.Scan() {
				l := sc.Text()
				if strings.Contains(l, "showinfo") {
					if m := ptsRe.FindStringSubmatch(l); m != nil {
						if v, err := strconv.ParseFloat(m[1], 64); err == nil {
							ptsCh <- v
						}
					}
				} else if strings.Contains(strings.ToLower(l), "error") {
					errLines = append(errLines, l)
				}
			}
			close(ptsCh)
		}()
		buf := make([]byte, anaW*anaH*3)
		stopped := false
		for {
			if _, err := io.ReadFull(stdout, buf); err != nil {
				if !errors.Is(err, io.EOF) {
					*errp = fmt.Errorf("reading frames: %w", err)
				}
				break
			}
			pts, ok := <-ptsCh
			if !ok {
				*errp = errors.New("frame without timestamp from ffmpeg")
				break
			}
			if !yield(pts, buf) {
				stopped = true
				break
			}
		}
		if stopped || *errp != nil {
			cmd.Process.Kill()
		}
		io.Copy(io.Discard, stdout)
		for range ptsCh {
		}
		if err := cmd.Wait(); err != nil && !stopped && *errp == nil {
			*errp = fmt.Errorf("ffmpeg video decode: %w: %s", err, strings.Join(errLines, "; "))
		}
	}
}

// Pixel classes. Relative tests, so they tolerate the camera's white balance and exposure.
func isGreen(r, g, b byte) bool {
	m := max(int(r), int(b))
	return int(g) > m+30 && int(g)*10 > m*13
}

func isPink(r, g, b byte) bool {
	m := min(int(r), int(b))
	return m > int(g)+30 && m*10 > int(g)*13
}

type flashParams struct {
	RefSeconds float64 // the area is found on the per-pixel median of the frames in this first span
	MaxSearch  float64 // if no green area yet, slide the span forward up to this many seconds into the file
	MinArea    float64 // refuse an area smaller than this fraction of the image
	On, Off    float64 // hysteresis on the pink fraction
}

func defaultFlashParams() flashParams {
	return flashParams{RefSeconds: 0.5, MaxSearch: 15, MinArea: 0.01, On: 0.5, Off: 0.2}
}

// findArea returns the interior pixels of the largest 4-connected green component of ref.
func findArea(ref []byte, p flashParams) ([]int, FlashArea, error) {
	n := anaW * anaH
	green := make([]bool, n)
	for i := range n {
		green[i] = isGreen(ref[3*i], ref[3*i+1], ref[3*i+2])
	}
	label := make([]int, n) // 0 = none, else component id
	var best []int
	id := 0
	stack := []int{}
	for s := range n {
		if !green[s] || label[s] != 0 {
			continue
		}
		id++
		comp := []int{}
		stack = append(stack[:0], s)
		label[s] = id
		for len(stack) > 0 {
			i := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			comp = append(comp, i)
			x := i % anaW
			for _, j := range [4]int{i - 1, i + 1, i - anaW, i + anaW} {
				if (j == i-1 && x == 0) || (j == i+1 && x == anaW-1) || (j < 0) || (j >= n) {
					continue
				}
				if green[j] && label[j] == 0 {
					label[j] = id
					stack = append(stack, j)
				}
			}
		}
		if len(comp) > len(best) {
			best = comp
		}
	}
	if float64(len(best)) < p.MinArea*float64(n) {
		return nil, FlashArea{}, fmt.Errorf("no green area found (largest = %d px of %d; need ≥ %.0f%%): "+
			"is the green screen in the shot (searched the first %.0f s)?", len(best), n, p.MinArea*100, p.MaxSearch)
	}
	// Keep interior pixels only (all 4 neighbours in the area): edges mix with the surroundings.
	bid := label[best[0]]
	in := func(j int) bool { return j >= 0 && j < n && label[j] == bid }
	area := FlashArea{X0: anaW, Y0: anaH, X1: -1, Y1: -1}
	var px []int
	for _, i := range best {
		x, y := i%anaW, i/anaW
		if x == 0 || x == anaW-1 || !in(i-1) || !in(i+1) || !in(i-anaW) || !in(i+anaW) {
			continue
		}
		px = append(px, i)
		area.X0, area.Y0, area.X1, area.Y1 = min(area.X0, x), min(area.Y0, y), max(area.X1, x), max(area.Y1, y)
	}
	area.Pixels = len(px)
	if len(px) == 0 {
		px = best
		area.Pixels = len(px)
	}
	return px, area, nil
}

// medianFrame returns the per-pixel, per-channel median of frames.
func medianFrame(frames [][]byte) []byte {
	out := make([]byte, len(frames[0]))
	col := make([]byte, len(frames))
	for i := range out {
		for k, f := range frames {
			col[k] = f[i]
		}
		slices.Sort(col)
		out[i] = col[len(col)/2]
	}
	return out
}

// detectFlashes finds green→pink onsets.
//
// The flashing area is the largest green blob of the reference image (median of the first
// RefSeconds). Each frame gets the fraction of that area that is pink. A frame with timestamp
// pts covers [pts, pts+dt); its fraction is placed at the middle of that interval, and the onset
// is where the fraction crosses On (linear interpolation between frames), with hysteresis.
// FlashResult is detectFlashes' output.
type FlashResult struct {
	Flashes []Flash
	Area    FlashArea
	Px      []int     // analysis pixels of the area
	Ref     []byte    // reference image (anaW×anaH RGB)
	Times   []float64 // per frame: mid-interval time
	Fracs   []float64 // per frame: pink fraction of the area
	Skipped float64   // seconds skipped at the start before the green area appeared
}

func detectFlashes(frames iter.Seq2[float64, []byte], p flashParams) (FlashResult, error) {
	var res FlashResult
	var refFrames [][]byte
	var refPts []float64
	var px []int
	var area FlashArea
	var flashes []Flash
	var fracs []float64 // per-frame pink fraction (for reports/plots)
	var t0, firstPts, skipped float64
	started := false

	var prevT, prevF float64
	havePrev, high := false, false
	var prevPts float64
	var dt float64 // last frame interval

	process := func(pts float64, f []byte) {
		if havePrev {
			dt = pts - prevPts
		}
		cnt := 0
		for _, i := range px {
			if isPink(f[3*i], f[3*i+1], f[3*i+2]) {
				cnt++
			}
		}
		frac := float64(cnt) / float64(len(px))
		t := pts + dt/2 // middle of this frame's interval (dt known after the first frame)
		fracs = append(fracs, frac)
		res.Times = append(res.Times, t)
		switch {
		case !high && frac >= p.On:
			on := t
			if havePrev && frac > prevF {
				on = prevT + (t-prevT)*(p.On-prevF)/(frac-prevF)
			}
			flashes = append(flashes, Flash{Onset: on, Peak: frac})
			high = true
		case high && frac < p.Off:
			high = false
		case high:
			flashes[len(flashes)-1].Peak = max(flashes[len(flashes)-1].Peak, frac)
		}
		prevT, prevF, prevPts, havePrev = t, frac, pts, true
	}

	for pts, f := range frames {
		if !started {
			t0, firstPts, started = pts, pts, true
		}
		if px == nil {
			refFrames = append(refFrames, slices.Clone(f))
			refPts = append(refPts, pts)
			if pts-t0 < p.RefSeconds {
				continue
			}
			var err error
			res.Ref = medianFrame(refFrames)
			px, area, err = findArea(res.Ref, p)
			if err != nil {
				// Not on screen yet (e.g. a page still loading): drop this span, try the next one.
				if pts-firstPts < p.MaxSearch {
					refFrames, refPts, t0 = nil, nil, pts
					res.Ref = nil
					continue
				}
				return res, err
			}
			if refPts[0] > firstPts {
				skipped = refPts[0] - firstPts
			}
			for k, rf := range refFrames {
				process(refPts[k], rf)
			}
			refFrames = nil
			continue
		}
		process(pts, f)
	}
	if px == nil {
		if len(refFrames) == 0 {
			return res, errors.New("no video frames")
		}
		var err error
		res.Ref = medianFrame(refFrames)
		if px, area, err = findArea(res.Ref, p); err != nil {
			return res, err
		}
		for k, rf := range refFrames {
			process(refPts[k], rf)
		}
	}
	res.Flashes, res.Area, res.Px, res.Fracs, res.Skipped = flashes, area, px, fracs, skipped
	return res, nil
}
