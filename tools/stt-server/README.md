# Lokaler STT-Dienst (Transcribe 2 Nano)

Python-Vorlage für den lokalen Sprachpfad von Luno (M1,
`docs/luno-produktplan.md`). Go enthält keinen ML-Code; dieser
Dienst läuft separat auf Loopback.

## Start

```powershell
python -m venv .venv
.venv\Scripts\pip install torch transformers soundfile
.venv\Scripts\python stt_server.py
```

- Bindung: `127.0.0.1:18490` (Port per `LUNO_STT_PORT` änderbar)
- Modell: `CohereLabs/cohere-transcribe-2.0-nano`
  (per `LUNO_STT_MODEL` änderbar), Apache 2.0
- Endpunkte: `GET /health`, `POST /transcribe` (WAV-Body → `{"text": ...}`)

## In Sturzflug aktivieren

```json
{
  "voice_stt_provider": "local",
  "local_stt_base_url": "http://127.0.0.1:18490",
  "local_stt_model": "cohere-transcribe-2-nano"
}
```

Alternativ Prozess-Adapter ohne HTTP-Dienst: `local_stt_command`
auf ein Kommando setzen, das WAV von stdin liest und
`{"text": "..."}` auf stdout schreibt.

## Sprecher-Gate (optional)

Das ECAPA-Gate ist ein zweiter, gleichartiger Dienst:
`POST /assess` (WAV-Body → `{"score": 0.0-1.0, "enrolled": true}`),
Default-Port 18491, Aktivierung per `speaker_gate_enabled: true`.
Ohne Enrollment antwortet der Dienst mit `enrolled: false` und das
Gate ist wirkungslos — Enrollment ist optional (Onboarding).
