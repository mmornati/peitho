"""Generates the explainer's voice over with Kokoro (Apache-2.0 model).

    pip install kokoro-onnx soundfile
    # kokoro-v1.0.onnx and voices-v1.0.bin from
    # https://github.com/thewh1teagle/kokoro-onnx/releases/tag/model-files-v1.1
    python site/scripts/voiceover.py /path/to/model/dir

Writes site/video/voice.mp3 and site/video/cues.json (start and end of each
scene, in seconds). Needs ffmpeg.
"""
import json
import pathlib
import subprocess
import sys
import tempfile

import numpy as np
import soundfile as sf
from kokoro_onnx import Kokoro

root = pathlib.Path(__file__).resolve().parents[2]
video = root / "site" / "video"
model = pathlib.Path(sys.argv[1] if len(sys.argv) > 1 else ".")
script = json.loads((video / "script.json").read_text())
k = Kokoro(str(model / "kokoro-v1.0.onnx"), str(model / "voices-v1.0.bin"))

rate = 24000
lead = 0.8  # silence before the first scene
parts = [np.zeros(int(lead * rate), dtype=np.float32)]
t = lead
cues = []
for s in script["scenes"]:
    audio, sr = k.create(s["say"], voice=script["voice"], speed=1.0, lang="en-us")
    assert sr == rate
    d = len(audio) / rate
    cues.append({"id": s["id"], "start": round(t, 3), "end": round(t + d, 3)})
    parts += [audio.astype(np.float32), np.zeros(int(script["gap"] * rate), dtype=np.float32)]
    t += d + script["gap"]
    print(f"{s['id']:8} {d:5.1f}s")
parts.append(np.zeros(int(1.5 * rate), dtype=np.float32))
total = t + 1.5

with tempfile.TemporaryDirectory() as tmp:
    wav = pathlib.Path(tmp) / "voice.wav"
    sf.write(wav, np.concatenate(parts), rate)
    subprocess.run(["ffmpeg", "-y", "-loglevel", "error", "-i", str(wav), "-ac", "1", "-b:a", "64k",
                    "-af", "loudnorm=I=-16:TP=-1.5:LRA=11", str(video / "voice.mp3")], check=True)
(video / "cues.json").write_text(json.dumps({"duration": round(total, 3), "scenes": cues}, indent=2) + "\n")
print(f"total {total:.1f}s")
