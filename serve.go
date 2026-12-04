package main

import (
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

//go:embed web/latency.html
var pageHTML []byte

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:8080", "listen address")
	events := fs.Int("events", NumEvents, "events per run (one per second); e.g. 300 for a 5 min run")
	video := fs.String("video", "", "test video to serve (default: generated once into the user cache dir)")
	runDir := fs.String("runs", "recordings", "where to save per-run info (what the browser reports)")
	snapshot := fs.String("snapshot", "", "optional command run at each run start; its output is saved with the run info\n"+
		"(e.g. scripts/linux-audio-snapshot.sh for PipeWire/PulseAudio routing, codec and latencies)")
	fs.Parse(args)

	if *video == "" {
		dir, err := os.UserCacheDir()
		if err != nil {
			dir = os.TempDir()
		}
		dir = filepath.Join(dir, "avlat")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		*video = filepath.Join(dir, fmt.Sprintf("avlat-test-%d.webm", *events))
		if _, err := os.Stat(*video); err != nil {
			fmt.Fprintf(os.Stderr, "generating the test video (once)…\n")
			if err := genVideo(*video, *events, 1280, 720); err != nil {
				return err
			}
		}
	} else if _, err := os.Stat(*video); err != nil {
		return fmt.Errorf("test video: %w", err)
	}

	st := stim()
	st.NumEvents = *events
	mux := http.NewServeMux()
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(pageHTML)
	})
	mux.HandleFunc("/stim.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(st)
	})
	mux.HandleFunc("POST /run-info", func(w http.ResponseWriter, r *http.Request) {
		handleRunInfo(w, r, *runDir, *snapshot)
	})
	mux.HandleFunc("/test.webm", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/webm")
		http.ServeFile(w, r, *video) // supports Range requests (needed for seeking/buffering)
	})
	fmt.Fprintf(os.Stderr, "serving on http://%s/  (%d events)\n  http://%s/?mode=video&label=<run-name>\n"+
		"  http://%s/?mode=html&label=<run-name>\n", *addr, *events, *addr, *addr)
	return http.ListenAndServe(*addr, mux)
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

// handleRunInfo is called by the page a few seconds into a run, while sound is playing. It saves what
// the browser reports (user agent, AudioContext base/output latency) as <runs>/<date>_<label>.txt,
// plus the output of the optional snapshot command, so each recording is self-describing.
func handleRunInfo(w http.ResponseWriter, r *http.Request, dir, snapshot string) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64*1024))
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	var info map[string]any
	if err := json.Unmarshal(body, &info); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	label, _ := info["label"].(string)
	if label == "" {
		mode, _ := info["mode"].(string)
		label = mode + "_" + time.Now().Format("150405")
	}
	name := time.Now().Format("2006-01-02") + "_" + unsafeName.ReplaceAllString(label, "-")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s — %s\n\n## browser (reported by the page)\n", name, time.Now().Format(time.RFC3339))
	pretty, _ := json.MarshalIndent(info, "", "  ")
	b.Write(pretty)
	b.WriteString("\n")
	if snapshot != "" {
		out, err := exec.Command(snapshot).CombinedOutput()
		fmt.Fprintf(&b, "\n## %s\n%s", snapshot, out)
		if err != nil {
			fmt.Fprintf(&b, "(exit: %v)\n", err)
		}
	}
	path := filepath.Join(dir, name+".txt")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	fmt.Fprintf(os.Stderr, "run info saved: %s\n", path)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"file": filepath.Base(path)})
}
