"""Summarize labelled Aide room timing logs without reading speech or names."""

import argparse
from collections import Counter, defaultdict
import json
import math
from pathlib import Path


def summarize(paths):
    metrics = defaultdict(list)
    outcomes = Counter()
    for path in paths:
        captures = {}
        transcriptions = {}
        ready = {}
        for line in path.read_text().splitlines():
            event = json.loads(line)
            stage = event["stage"]
            capture = event["session"], event.get("capture_id")
            job = event["session"], event.get("job_id")
            if stage == "capture":
                captures[capture] = event.get("last_voice_ms")
            elif stage == "transcription_done" and capture in captures and not event.get("reason"):
                last_voice = captures[capture]
                if last_voice is not None and event["at_ms"] >= last_voice:
                    transcriptions[capture] = event["at_ms"] - last_voice
            elif stage == "audio_ready":
                ready[job] = event["at_ms"]
                for field in ("thinking_ms", "synthesis_ms"):
                    if field in event:
                        metrics[field].append(event[field])
            elif stage == "playback_start":
                last_voice = event.get("last_voice_ms")
                if last_voice is not None and event["at_ms"] >= last_voice:
                    metrics["speech_end_to_playback_ms"].append(event["at_ms"] - last_voice)
                if capture in transcriptions:
                    metrics["capture_to_transcribed_ms"].append(transcriptions[capture])
                if job in ready:
                    metrics["audio_ready_to_playback_ms"].append(event["at_ms"] - ready[job])
            elif stage in {"expiry", "address_check", "playback_finish", "playback_pause", "voice_retry", "turn_disposition"}:
                outcomes[(stage, event.get("reason") or event.get("kind") or "completed")] += 1
    return {
        "timings": {
            name: {"n": len(values), "p50": percentile(values, 0.50), "p95": percentile(values, 0.95)}
            for name, values in sorted(metrics.items())
        },
        "outcomes": {f"{stage}/{reason}": count for (stage, reason), count in sorted(outcomes.items())},
    }


def percentile(values, quantile):
    return sorted(values)[math.ceil(len(values) * quantile) - 1]


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--quiet", type=Path, nargs="+", required=True)
    parser.add_argument("--busy", type=Path, nargs="+", required=True)
    args = parser.parse_args()
    print(json.dumps({"quiet": summarize(args.quiet), "busy": summarize(args.busy)}, indent=2))
