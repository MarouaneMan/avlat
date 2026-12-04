#!/usr/bin/env bash
# Prints the Linux audio state (PipeWire / PulseAudio): default sink, which sink each app plays to,
# Bluetooth codec, reported latencies. Pass it to `avlat serve -snapshot scripts/linux-audio-snapshot.sh`
# to have it saved automatically with each run, or run it by hand while something plays.
set -u
echo "## default sink"; pactl get-default-sink
echo; echo "## sinks"
pactl list sinks | grep -E '^Sink|Name:|Description:|State:|Latency:|Sample Specification'
echo; echo "## playing streams (app → sink id)"
pactl list sink-inputs | grep -E '^Sink Input|Sink:|application.name|Latency|node.latency'
echo; echo "## sink ids"; pactl list sinks short
echo; echo "## bluetooth codec"
pw-dump 2>/dev/null | grep -oE '"api\.bluez5\.(codec|profile)": *"[^"]*"' | sort -u
echo; echo "## pipewire clock"
pw-metadata -n settings 2>/dev/null | grep -E 'clock\.(rate|quantum)'
