#!/usr/bin/env python3
"""Luno lokaler STT-Dienst — Cohere Transcribe 2 Nano (Vorlage).

Startet einen Loopback-HTTP-Dienst, den Sturzflug über
`local_stt_base_url` (Default http://127.0.0.1:18490) anspricht:

    GET  /health      -> {"ok": true, "model": "..."}
    POST /transcribe  -> WAV (16 kHz mono) im Body, Antwort {"text": "..."}

Messwerte des Modells (strategiert-1, RTX 4070, 2026-12-19):
WER 3,3 % auf Klaus' Fish-Korpus, p50 0,41 s je Äußerung,
909 MiB VRAM, Ladezeit ~3 s. Das große 2B-Modell ist praktisch
gleich genau und doppelt so langsam — Nano ist der Standard.

Einrichtung (einmalig, auf dem Rechner, auf dem Luno läuft):

    python -m venv .venv
    .venv\\Scripts\\pip install torch transformers soundfile
    .venv\\Scripts\\python stt_server.py

Achtung aus der Messung: pip ersetzt CUDA-torch gern durch die
CPU-Version — Installationsreihenfolge prüfen (zuerst torch mit
CUDA-Index, dann transformers). Auf Windows `use_kernels=False`
setzen (Hub-Kernels brauchen Triton).

Das Modell wird beim Start geladen und bleibt warm. Der Dienst
bindet ausschließlich an 127.0.0.1; kein Audio verlässt den Rechner.
"""

import io
import json
import os
from http.server import BaseHTTPRequestHandler, HTTPServer

MODEL_ID = os.environ.get("LUNO_STT_MODEL", "CohereLabs/cohere-transcribe-2.0-nano")
HOST = "127.0.0.1"
PORT = int(os.environ.get("LUNO_STT_PORT", "18490"))

_processor = None
_model = None


def load_model():
    """Modell einmalig laden (lazy beim ersten Request oder beim Start)."""
    global _processor, _model
    if _model is not None:
        return
    import torch
    from transformers import AutoModelForSpeechSeq2Seq, AutoProcessor

    device = "cuda" if torch.cuda.is_available() else "cpu"
    _processor = AutoProcessor.from_pretrained(MODEL_ID)
    _model = AutoModelForSpeechSeq2Seq.from_pretrained(
        MODEL_ID, torch_dtype=torch.float16 if device == "cuda" else torch.float32
    ).to(device)
    _model.eval()


def transcribe(wav_bytes: bytes) -> str:
    import soundfile as sf
    import torch

    load_model()
    audio, sr = sf.read(io.BytesIO(wav_bytes), dtype="float32")
    if audio.ndim > 1:
        audio = audio.mean(axis=1)
    inputs = _processor(audio, sampling_rate=sr, return_tensors="pt")
    device = next(_model.parameters()).device
    inputs = {k: v.to(device) for k, v in inputs.items()}
    with torch.no_grad():
        ids = _model.generate(**inputs, max_new_tokens=256)
    return _processor.batch_decode(ids, skip_special_tokens=True)[0].strip()


class Handler(BaseHTTPRequestHandler):
    def _json(self, code, obj):
        body = json.dumps(obj).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path == "/health":
            self._json(200, {"ok": True, "model": MODEL_ID})
        else:
            self._json(404, {"error": "not found"})

    def do_POST(self):
        if self.path != "/transcribe":
            self._json(404, {"error": "not found"})
            return
        length = int(self.headers.get("Content-Length", "0"))
        wav = self.rfile.read(length)
        if len(wav) < 44:
            self._json(400, {"error": "invalid wav"})
            return
        try:
            self._json(200, {"text": transcribe(wav)})
        except Exception as exc:  # Dienst bleibt ehrlich statt zu raten
            self._json(500, {"error": str(exc)})

    def log_message(self, fmt, *args):  # kein Audio/Log-Rauschen
        pass


if __name__ == "__main__":
    load_model()
    print(f"Luno STT: {MODEL_ID} auf http://{HOST}:{PORT}")
    HTTPServer((HOST, PORT), Handler).serve_forever()
