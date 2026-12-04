package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
)

func summaryText(a *Analysis) string {
	var b strings.Builder
	s := a.Stats
	fmt.Fprintf(&b, "file:     %s\n", a.File)
	fmt.Fprintf(&b, "video:    %s %dx%d %.2f fps   audio: %s\n", a.Probe.VideoCodec, a.Probe.W, a.Probe.H, a.Probe.FPS, a.Probe.AudioCodec)
	fmt.Fprintf(&b, "found:    %d flashes, %d beeps, %d paired\n", len(a.Flash.Flashes), len(a.Beeps), s.N)
	if a.CalibMs != 0 {
		fmt.Fprintf(&b, "calib:    %.2f ms subtracted\n", a.CalibMs)
	}
	if s.N > 0 {
		fmt.Fprintf(&b, "delta = audio − video (positive = sound late)\n")
		fmt.Fprintf(&b, "  median %7.1f ms   mean %7.1f ms   std %5.1f ms\n", s.Median, s.Mean, s.Std)
		fmt.Fprintf(&b, "  min    %7.1f ms   p10  %7.1f ms   p90 %7.1f ms   max %7.1f ms\n", s.Min, s.P10, s.P90, s.Max)
		fmt.Fprintf(&b, "  drift  %+7.2f ms/min\n", s.SlopeMsPerMin)
	}
	for _, w := range a.Warnings {
		fmt.Fprintf(&b, "warning:  %s\n", w)
	}
	return b.String()
}

func writeReport(a *Analysis, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "summary.txt"), []byte(summaryText(a)), 0o644); err != nil {
		return err
	}
	var csv strings.Builder
	csv.WriteString("n,flash_s,beep_s,delta_ms,flash_peak,beep_level\n")
	for _, e := range a.Events {
		f := func(v float64, prec int) string {
			if math.IsNaN(v) {
				return ""
			}
			return fmt.Sprintf("%.*f", prec, v)
		}
		fmt.Fprintf(&csv, "%d,%s,%s,%s,%.3f,%s\n", e.N, f(e.Flash, 5), f(e.Beep, 5), f(e.DeltaMs, 2), e.Peak, f(e.Level, 5))
	}
	for _, b := range a.UnpairedBeeps {
		fmt.Fprintf(&csv, ",,%.5f,,,%.5f\n", b.Onset, b.Level)
	}
	if err := os.WriteFile(filepath.Join(dir, "events.csv"), []byte(csv.String()), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "deltas.svg"), []byte(deltasSVG(a)), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "trace.svg"), []byte(traceSVG(a)), 0o644); err != nil {
		return err
	}
	return writeAreaPNG(a, filepath.Join(dir, "area.png"))
}

// niceStep picks a 1/2/5×10^k tick step giving about n ticks over span.
func niceStep(span float64, n int) float64 {
	if span <= 0 {
		return 1
	}
	raw := span / float64(n)
	p := math.Pow(10, math.Floor(math.Log10(raw)))
	for _, m := range []float64{1, 2, 5, 10} {
		if m*p >= raw {
			return m * p
		}
	}
	return 10 * p
}

const svgHead = `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" font-family="sans-serif" font-size="12">
<rect width="100%%" height="100%%" fill="#fff"/>
`

// deltasSVG: delta (ms) per event over time, with the median line.
func deltasSVG(a *Analysis) string {
	const W, H, ml, mr, mt, mb = 900, 360, 60, 20, 30, 40
	pw, ph := float64(W-ml-mr), float64(H-mt-mb)
	var b strings.Builder
	fmt.Fprintf(&b, svgHead, W, H, W, H)
	fmt.Fprintf(&b, `<text x="%d" y="18" font-weight="bold">%s — delta = audio − video (ms), median %.1f ms, n=%d</text>`+"\n",
		ml, xmlEsc(filepath.Base(a.File)), a.Stats.Median, a.Stats.N)
	var t0, t1 float64 = math.Inf(1), math.Inf(-1)
	var d0, d1 float64 = math.Inf(1), math.Inf(-1)
	for _, e := range a.Events {
		t0, t1 = math.Min(t0, e.Flash), math.Max(t1, e.Flash)
		if !math.IsNaN(e.DeltaMs) {
			d0, d1 = math.Min(d0, e.DeltaMs), math.Max(d1, e.DeltaMs)
		}
	}
	if a.Stats.N == 0 {
		b.WriteString(`<text x="60" y="60">no paired events</text></svg>`)
		return b.String()
	}
	d0, d1 = math.Min(d0, 0), math.Max(d1, 0) // always show 0
	pad := math.Max(5, (d1-d0)*0.1)
	d0, d1 = d0-pad, d1+pad
	if t1 <= t0 {
		t1 = t0 + 1
	}
	x := func(t float64) float64 { return ml + (t-t0)/(t1-t0)*pw }
	y := func(d float64) float64 { return mt + (d1-d)/(d1-d0)*ph }
	// grid + y ticks
	st := niceStep(d1-d0, 6)
	for v := math.Ceil(d0/st) * st; v <= d1; v += st {
		fmt.Fprintf(&b, `<line x1="%d" x2="%d" y1="%.1f" y2="%.1f" stroke="%s"/>`+"\n", ml, W-mr, y(v), y(v), map[bool]string{true: "#888", false: "#e5e5e5"}[math.Abs(v) < st/2])
		fmt.Fprintf(&b, `<text x="%d" y="%.1f" text-anchor="end" dy="4">%g</text>`+"\n", ml-6, y(v), v)
	}
	sx := niceStep(t1-t0, 10)
	for v := math.Ceil(t0/sx) * sx; v <= t1; v += sx {
		fmt.Fprintf(&b, `<text x="%.1f" y="%d" text-anchor="middle">%g s</text>`+"\n", x(v), H-mb+18, v)
	}
	fmt.Fprintf(&b, `<line x1="%d" x2="%d" y1="%.1f" y2="%.1f" stroke="#d33" stroke-dasharray="6 4"/>`+"\n", ml, W-mr, y(a.Stats.Median), y(a.Stats.Median))
	for _, e := range a.Events {
		if math.IsNaN(e.DeltaMs) {
			fmt.Fprintf(&b, `<text x="%.1f" y="%d" text-anchor="middle" fill="#d33">×</text>`+"\n", x(e.Flash), H-mb-4)
			continue
		}
		fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="3.5" fill="#2563eb"><title>#%d t=%.3f s delta=%.1f ms</title></circle>`+"\n",
			x(e.Flash), y(e.DeltaMs), e.N, e.Flash, e.DeltaMs)
	}
	b.WriteString("</svg>\n")
	return b.String()
}

// traceSVG: per-frame pink fraction over the whole file, with flash onsets and beep onsets
// marked. Lets you see on real footage what the detectors saw.
func traceSVG(a *Analysis) string {
	const W, H, ml, mr, mt, mb = 1200, 260, 50, 20, 30, 40
	pw, ph := float64(W-ml-mr), float64(H-mt-mb)
	var b strings.Builder
	fmt.Fprintf(&b, svgHead, W, H, W, H)
	fmt.Fprintf(&b, `<text x="%d" y="18" font-weight="bold">%s — pink fraction of the area (blue), flash onsets (blue ticks), beep onsets (orange ticks)</text>`+"\n",
		ml, xmlEsc(filepath.Base(a.File)))
	ts := a.Flash.Times
	if len(ts) == 0 {
		b.WriteString("</svg>")
		return b.String()
	}
	t0, t1 := ts[0], ts[len(ts)-1]
	if t1 <= t0 {
		t1 = t0 + 1
	}
	x := func(t float64) float64 { return ml + (t-t0)/(t1-t0)*pw }
	y := func(f float64) float64 { return mt + (1-f)*ph }
	for _, v := range []float64{0, 0.5, 1} {
		fmt.Fprintf(&b, `<line x1="%d" x2="%d" y1="%.1f" y2="%.1f" stroke="#e5e5e5"/><text x="%d" y="%.1f" text-anchor="end" dy="4">%g</text>`+"\n",
			ml, W-mr, y(v), y(v), ml-6, y(v), v)
	}
	sx := niceStep(t1-t0, 12)
	for v := math.Ceil(t0/sx) * sx; v <= t1; v += sx {
		fmt.Fprintf(&b, `<text x="%.1f" y="%d" text-anchor="middle">%g s</text>`+"\n", x(v), H-mb+18, v)
	}
	// Downsample to one max per pixel column so long files stay small but flashes stay visible.
	cols := make([]float64, int(pw)+1)
	for i := range cols {
		cols[i] = -1
	}
	for i, t := range ts {
		c := int((t - t0) / (t1 - t0) * pw)
		cols[c] = math.Max(cols[c], a.Flash.Fracs[i])
	}
	b.WriteString(`<polyline fill="none" stroke="#2563eb" stroke-width="1" points="`)
	for c, v := range cols {
		if v >= 0 {
			fmt.Fprintf(&b, "%d,%.1f ", ml+c, y(v))
		}
	}
	b.WriteString("\"/>\n")
	for _, f := range a.Flash.Flashes {
		fmt.Fprintf(&b, `<line x1="%.1f" x2="%.1f" y1="%d" y2="%d" stroke="#2563eb" stroke-width="2"/>`+"\n", x(f.Onset), x(f.Onset), H-mb, H-mb+6)
	}
	for _, bp := range a.Beeps {
		fmt.Fprintf(&b, `<line x1="%.1f" x2="%.1f" y1="%d" y2="%d" stroke="#ea580c" stroke-width="2"/>`+"\n", x(bp.Onset), x(bp.Onset), mt-6, mt)
	}
	b.WriteString("</svg>\n")
	return b.String()
}

// writeAreaPNG saves the reference image ×4 with the detected flash area tinted, to check
// that the analyzer found the screen and not something else.
func writeAreaPNG(a *Analysis, path string) error {
	const k = 4
	ref := a.Flash.Ref
	if ref == nil {
		return nil
	}
	in := make([]bool, anaW*anaH)
	for _, i := range a.Flash.Px {
		in[i] = true
	}
	img := image.NewRGBA(image.Rect(0, 0, anaW*k, anaH*k))
	for yy := range anaH * k {
		for xx := range anaW * k {
			i := (yy/k)*anaW + xx/k
			r, g, bl := ref[3*i], ref[3*i+1], ref[3*i+2]
			if in[i] && (xx+yy)%8 < 2 { // hatch the area
				r, g, bl = 255, 0, 0
			}
			img.Set(xx, yy, color.RGBA{r, g, bl, 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func xmlEsc(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}
