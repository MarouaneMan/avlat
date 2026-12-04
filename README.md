# avlat — measure real audio/video latency with your phone's slow-motion camera

`avlat` measures how far the **sound** you hear lags (or leads) the **picture** you see. It measures
what reaches your eyes and ears, not what the software reports. No special hardware: a phone that
films at 240 fps and a few minutes.

Typical uses: Bluetooth headphones out of sync with video, browser A/V-sync bugs, comparing players,
audio routing setups (PipeWire, EasyEffects, virtual sinks), TVs and receivers.

```
$ avlat analyze recordings/brave_video_bt.MOV
found:    28 flashes, 28 beeps, 28 paired
delta = audio − video (positive = sound late)
  median   161.4 ms   mean   158.9 ms   std  19.4 ms
  min      134.4 ms   p10    137.3 ms   p90   186.6 ms   max   205.7 ms
  drift  -118.39 ms/min
```

## How it works

1. **A test signal** is played on the device under test: a green screen that turns **pink** for 50 ms,
   with a **1 kHz beep** that starts at exactly the same instant (frame- and sample-exact), once per
   second, 30 times.
2. **You film it** in slow motion (240 fps ≈ 4.2 ms per frame) with the headphone pressed against the
   phone's microphone.
3. **`avlat analyze`** finds every flash in the video and every beep in the audio, pairs them, and
   reports `delta = sound time − picture time` for each event, with stats and plots.

Detection:
- **Flashes**: the largest green area in the shot is the screen, wherever it is in the frame (small green
  objects are ignored). For each frame, it measures how much of that area is pink. The onset is where it
  crosses 50 %, interpolated between frames. Frames are downscaled to 160×90 first: precision comes
  from the frame rate, not the resolution.
- **Beeps**: lock-in detection at 1 kHz (multiply by a 1 kHz sine and cosine, average over 50 ms), which
  ignores room noise, hum and voices. The onset is a line fit on the rising edge, accurate to under 1 ms.
- Both streams are read on the file's own clock, with codec delays (AAC priming, Opus pre-skip) handled.

Accuracy, checked by the test suite:

| check | result |
|---|---|
| the generated test video itself (should be 0) | 0.3 ms |
| simulated 240 fps phone file with the audio shifted +150 ms | 148.2 ms¹ |
| beep timing in a noisy room (hum 3× louder than the beep, hiss, clicks) | ≤ 1.1 ms |
| flash timing on simulated 240 fps footage with a 16 ms screen scan | ≤ 0.25 ms |

¹ The 1.8 ms gap comes from how the fake file is made (snapping to the 240 fps grid + AAC rounding),
not from the analyzer.

In practice, the limit is the camera: about ±2 ms per event at 240 fps. That's far below what anyone
can perceive (≈ 40 ms).

## Two test modes

| URL | what plays | what it measures |
|---|---|---|
| `/?mode=video` | the test video in a `<video>` element | **A/V sync**: the player should delay the picture by the audio output latency, so a correct player gives ≈ 0 |
| `/?mode=html` | flash via `requestAnimationFrame` + beep via Web Audio, triggered together | **raw output latency**: nothing compensates, so you get the full audio delay |

You can also upload the test video (`avlat gen`) to YouTube or play it in any player, and film that.

## Install

Needs **Go ≥ 1.23** and **ffmpeg/ffprobe** (with libvpx-vp9 and libopus, as in most builds) on the computer.

```
git clone <this repo> && cd avlat
go build -o avlat .
```

## Quick start

```
./avlat serve
```
Open `http://127.0.0.1:8080/?mode=video&label=my-first-run` in the browser you want to test. The test
video is generated on first use.

Then record:
1. Phone camera in **slow motion, 240 fps**. Landscape, with the green area filling most of the shot. Lock
   exposure/focus (on iPhone: long-press the screen → *AE/AF LOCK*) so the flashes don't change exposure.
2. Press the headphone (or put the speaker close) against the phone's **microphone**.
3. Start filming, wait 1 s, click **Start** on the page. Stop after the 30th flash (~31 s).
4. Copy the **original** file to the computer (see below), then:

```
./avlat analyze my-first-run.MOV          # → results/my-first-run/
```

Outputs in `results/<name>/`:
- `summary.txt`: count, median, mean, std, percentiles, drift (ms/min).
- `events.csv`: one row per event (flash time, beep time, delta).
- `deltas.svg`: delta per event over time. Steps or slopes here mean the sync is drifting.
- `trace.svg`: pink fraction of the screen for every frame, with flash and beep onsets marked. Use it to
  check what the detectors saw.
- `area.png`: the area the analyzer watched (red hatching). Check it if numbers look odd.

### Getting the original slow-motion file

The analyzer needs the **original** file, where the video is 240 fps and the audio plays at normal
speed. Shared or exported versions are usually re-timed: the slowed-down video gets stretched audio,
which ruins the measurement. `avlat analyze` detects a stretched timeline and refuses it.

- **iPhone**: transfer over USB, not AirDrop or the share sheet. Set *Settings → Photos → Transfer to
  Mac or PC → Keep Originals*. On macOS, use *Image Capture*. On Windows, use Explorer → DCIM. On Linux,
  use AFC: `gio mount afc://<device-id>/` (or `ifuse`), then `DCIM/100APPLE/IMG_xxxx.MOV`.
- **Android**: copy the file from `DCIM/Camera` over USB. Some phones save slow motion already
  re-timed to 30 fps; if `analyze` refuses the file, check the camera's slow-motion settings.

## Options worth knowing

```
avlat serve -events 300                  # 5-minute run (drift over time)
avlat serve -snapshot scripts/linux-audio-snapshot.sh
avlat analyze -peak-frac 0.1 file.MOV    # quiet recording (small earbuds): lower the beep threshold
avlat analyze -calib-ms 3.5 file.MOV     # subtract the camera's own A/V offset
avlat gen -o test.webm -events 300       # the test video as a file (YouTube, VLC, TV…)
```

**Run info.** 5 s after Start, the page sends what the browser *believes* about its own audio
(`AudioContext.baseLatency` and `outputLatency`, user agent) to the server. The server saves it as
`recordings/<date>_<label>.txt`. Comparing that belief with the measured delay is often the whole
diagnosis (see the example below). With `-snapshot <command>`, the command's output is saved too. The
included `scripts/linux-audio-snapshot.sh` records PipeWire/PulseAudio routing (which app plays to which
sink), the Bluetooth codec and the reported latencies.

**Calibration (optional).** Phones may record sound and picture with a small offset of their own. It
cancels out when you compare setups, but matters if you want absolute numbers. Film a hand clap about
30 cm from the phone, then:
```
avlat calib clap.MOV                      # writes frames.png: frames around the clap, with timestamps
avlat calib -frame-time 2.4375 clap.MOV   # timestamp of the first frame where the hands touch
```
It prints the offset to pass as `-calib-ms`.

## Example: why was a browser out of sync on Bluetooth?

Brave on Linux, Bluetooth headphones, playing the test video. Same setup, two audio routes:

| audio route | measured delta |
|---|---|
| browser → EasyEffects virtual sink → headphones | **+161 ms** (sound late) |
| browser → headphones directly | **−22 ms** (in sync) |

![through the virtual sink](docs/example-through-virtual-sink.svg)
![directly](docs/example-direct.svg)

The virtual sink reports almost no latency (with other earbuds, the page showed `outputLatency` = 32 ms through
the virtual sink vs 176 ms direct), so the browser never learns about the ~200 ms Bluetooth delay
behind it and doesn't delay the picture. Firefox measured the same way through the virtual sink, so it's
a routing problem, not a browser bug. (On Linux, check `pactl list sink-inputs`: an app pinned to a
virtual sink by WirePlumber stays there whatever your default output is.)

The plots also show the browser's sync drifting by ~1 ms/s with ~17 ms (one screen refresh) jumps. That
kind of detail is hard to see any other way.

## Limitations

- Needs a camera that records **240 fps with sound** (120 fps works with half the precision).
- Sound is picked up by the phone microphone: keep the headphone pressed against it, in a reasonably
  quiet room.
- The screen's own scan-out (~16 ms top to bottom at 60 Hz) and the camera's rolling shutter spread a
  flash over a few frames. The 50 % rule treats every run the same way, so comparisons stay valid.
- One event per second, so delays must stay under ~500 ms to be paired unambiguously
  (`-lo-ms` / `-hi-ms` change the window).

## Development

```
go test ./...      # unit tests + end-to-end tests (need ffmpeg; the fake-phone test needs libx264)
```
Standard library only. ffmpeg/ffprobe are called as subprocesses for encoding and decoding.

## License

MIT, see [LICENSE](LICENSE).
