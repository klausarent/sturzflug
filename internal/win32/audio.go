//go:build windows

package win32

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	waveMapper         = ^uintptr(0) // (UINT)-1
	waveFormatPCM      = 1
	callbackEvent      = 0x00050000
	whdrDone           = 0x00000001
	whdrPrepared       = 0x00000002
	mmSysErrNoError    = 0
	targetSampleRate   = 16000
	chunkMs            = 40
	numWaveBuffers     = 8
	preRollSamples     = targetSampleRate * 2 / 5 // 400 ms so first syllable ("Luno"/"Öff...") is never clipped
	maxCaptureSamples  = targetSampleRate * 14
	vadSilenceChunks   = 11 // 11 * 40ms = 440 ms trailing silence ends a hands-free utterance
	vadOnsetChunks     = 2  // 2 * 40ms = 80 ms speech onset debounce
	vadMinSpeechChunks = 6  // >= 240 ms of active speech required (ignores brief keyboard taps / clicks)
	vadWarmupChunks    = 18 // ignore first 720 ms after waveInStart (mic-init pop & noise-floor calibration)
)

// Utterance is a complete hands-free VAD speech segment ready for STT.
type Utterance struct {
	WAV     []byte
	DurSec  float64
	RawPeak float64
}

var (
	modWinmm = windows.NewLazySystemDLL("winmm.dll")

	procWaveInGetNumDevs      = modWinmm.NewProc("waveInGetNumDevs")
	procWaveInGetDevCapsW     = modWinmm.NewProc("waveInGetDevCapsW")
	procWaveInOpen            = modWinmm.NewProc("waveInOpen")
	procWaveInClose           = modWinmm.NewProc("waveInClose")
	procWaveInPrepareHeader   = modWinmm.NewProc("waveInPrepareHeader")
	procWaveInUnprepareHeader = modWinmm.NewProc("waveInUnprepareHeader")
	procWaveInAddBuffer       = modWinmm.NewProc("waveInAddBuffer")
	procWaveInStart           = modWinmm.NewProc("waveInStart")
	procWaveInStop            = modWinmm.NewProc("waveInStop")
	procWaveInReset           = modWinmm.NewProc("waveInReset")
)

type waveFormatEx struct {
	wFormatTag      uint16
	nChannels       uint16
	nSamplesPerSec  uint32
	nAvgBytesPerSec uint32
	nBlockAlign     uint16
	wBitsPerSample  uint16
	cbSize          uint16
}

type waveHdr struct {
	lpData          uintptr
	dwBufferLength  uint32
	dwBytesRecorded uint32
	dwUser          uintptr
	dwFlags         uint32
	dwLoops         uint32
	lpNext          uintptr
	reserved        uintptr
}

type waveInCapsW struct {
	wMid           uint16
	wPid           uint16
	vDriverVersion uint32
	szPname        [32]uint16
	dwFormats      uint32
	wChannels      uint16
	wReserved1     uint16
}

// Compile-time ABI checks for 64-bit Windows WinMM structs.
var (
	_ [48 - unsafe.Sizeof(waveHdr{})]byte
	_ [unsafe.Sizeof(waveHdr{}) - 48]byte
)

// AudioDeviceInfo describes an available Windows recording device.
type AudioDeviceInfo struct {
	ID       int
	Name     string
	Channels uint16
}

// ListAudioInputDevices enumerates Windows WaveIn recording devices.
func ListAudioInputDevices() []AudioDeviceInfo {
	n, _, _ := procWaveInGetNumDevs.Call()
	out := make([]AudioDeviceInfo, 0, int(n))
	for i := 0; i < int(n); i++ {
		var caps waveInCapsW
		r, _, _ := procWaveInGetDevCapsW.Call(uintptr(i), uintptr(unsafe.Pointer(&caps)), unsafe.Sizeof(caps))
		if r == mmSysErrNoError {
			out = append(out, AudioDeviceInfo{
				ID:       i,
				Name:     windows.UTF16ToString(caps.szPname[:]),
				Channels: caps.wChannels,
			})
		}
	}
	return out
}

// AudioRecorder continuously captures audio via WinMM CALLBACK_EVENT into a pre-roll ring
// and slices clean 16 kHz mono WAV payloads on Push-to-Talk boundaries.
type AudioRecorder struct {
	deviceID   int
	sampleRate int
	channels   int

	hWaveIn uintptr
	hEvent  windows.Handle
	pinner  runtime.Pinner
	headers [numWaveBuffers]waveHdr
	buffers [numWaveBuffers][]byte

	running atomic.Bool
	stopCh  chan struct{}
	doneCh  chan struct{}

	mu        sync.Mutex
	sessionID uint64
	recording bool
	preRoll   []int16
	captured  []int16
	lastRMS   float64
	nextBuf   int

	// Continuous hands-free VAD + realtime PCM streaming state
	wakeVADEnabled bool
	vadWarmupLeft  int
	vadActive      bool
	vadSpeechRun   int
	vadTotalSpeech int
	vadSilenceRun  int
	vadNoiseFloor  float64
	vadBuf         []int16
	utterances     chan Utterance

	streamEnabled atomic.Bool
	streamPCM     chan []byte
	streamAccum   []int16
	hpPrevX       float64
	hpPrevY       float64
}

// NewAudioRecorder constructs a recorder (deviceID < 0 selects Windows WAVE_MAPPER).
func NewAudioRecorder(deviceID int) *AudioRecorder {
	return &AudioRecorder{
		deviceID:      deviceID,
		preRoll:       make([]int16, 0, preRollSamples),
		vadNoiseFloor: 0.0015,
		utterances:    make(chan Utterance, 4),
		streamPCM:     make(chan []byte, 32),
		streamAccum:   make([]int16, 0, targetSampleRate/10),
	}
}

// SetStreamEnabled toggles continuous 80 ms PCM16 streaming for WebSocket live ASR.
func (a *AudioRecorder) SetStreamEnabled(enabled bool) {
	a.streamEnabled.Store(enabled)
}

// StreamPCM returns continuous 80 ms 16 kHz mono PCM16 chunks for realtime WebSocket streaming.
func (a *AudioRecorder) StreamPCM() <-chan []byte {
	return a.streamPCM
}

// SetWakeVAD enables or disables continuous hands-free utterance detection for wake-word mode.
func (a *AudioRecorder) SetWakeVAD(enabled bool) {
	a.mu.Lock()
	a.wakeVADEnabled = enabled
	if !enabled {
		a.vadActive = false
		a.vadSpeechRun = 0
		a.vadTotalSpeech = 0
		a.vadSilenceRun = 0
		a.vadBuf = nil
	}
	a.mu.Unlock()
}

// Utterances returns completed hands-free VAD WAV segments.
func (a *AudioRecorder) Utterances() <-chan Utterance {
	return a.utterances
}

// DiscardBuffers verwirft alle gepufferten Audiodaten (Pre-Roll,
// laufende Aufnahme, VAD- und Stream-Akkumulator). „Luno Pause“
// nutzt das, damit nach dem Schließen des Geräts kein Alt-Audio
// mehr versendet oder ausgewertet werden kann.
func (a *AudioRecorder) DiscardBuffers() {
	a.mu.Lock()
	a.preRoll = a.preRoll[:0]
	a.captured = nil
	a.recording = false
	a.vadBuf = nil
	a.vadActive = false
	a.vadSpeechRun = 0
	a.vadTotalSpeech = 0
	a.vadSilenceRun = 0
	a.streamAccum = a.streamAccum[:0]
	a.mu.Unlock()
	// Bereits übergebene Stream-Chunks aus der Warteschlange ziehen.
	for {
		select {
		case <-a.streamPCM:
		default:
			return
		}
	}
}

// Start opens the microphone with format fallback (16k Mono -> 48k Stereo -> 44.1k Stereo)
// and begins background capture into the pre-roll ring.
func (a *AudioRecorder) Start() error {
	if a.running.Load() {
		return nil
	}
	ev, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		return fmt.Errorf("CreateEvent failed: %w", err)
	}

	devID := waveMapper
	if a.deviceID >= 0 {
		devID = uintptr(a.deviceID)
	}

	type fmtCandidate struct {
		rate     int
		channels int
	}
	// Prefer native 48 kHz stereo (Intel Smart Sound / modern Windows 11 mic arrays)
	// over legacy Wave-Mapper 16 kHz mono resampling, which muffles/distorts speech.
	candidates := []fmtCandidate{
		{48000, 2},
		{48000, 1},
		{44100, 2},
		{44100, 1},
		{16000, 1},
	}

	var hWave uintptr
	var chosen fmtCandidate
	var lastCode uintptr
	for _, cand := range candidates {
		wf := waveFormatEx{
			wFormatTag:      waveFormatPCM,
			nChannels:       uint16(cand.channels),
			nSamplesPerSec:  uint32(cand.rate),
			wBitsPerSample:  16,
			nBlockAlign:     uint16(cand.channels * 2),
			nAvgBytesPerSec: uint32(cand.rate * cand.channels * 2),
		}
		code, _, _ := procWaveInOpen.Call(
			uintptr(unsafe.Pointer(&hWave)),
			devID,
			uintptr(unsafe.Pointer(&wf)),
			uintptr(ev),
			0,
			callbackEvent,
		)
		if code == mmSysErrNoError && hWave != 0 {
			chosen = cand
			lastCode = 0
			break
		}
		lastCode = code
	}
	if hWave == 0 {
		_ = windows.CloseHandle(ev)
		return fmt.Errorf("waveInOpen failed for all formats (mmresult=%d)", lastCode)
	}

	a.hWaveIn = hWave
	a.hEvent = ev
	a.sampleRate = chosen.rate
	a.channels = chosen.channels

	bytesPerChunk := (chosen.rate * chunkMs / 1000) * chosen.channels * 2
	for i := 0; i < numWaveBuffers; i++ {
		buf := make([]byte, bytesPerChunk)
		a.buffers[i] = buf
		a.pinner.Pin(&buf[0])
		a.pinner.Pin(&a.headers[i])
		a.headers[i] = waveHdr{
			lpData:         uintptr(unsafe.Pointer(&buf[0])),
			dwBufferLength: uint32(len(buf)),
		}
		if code, _, _ := procWaveInPrepareHeader.Call(hWave, uintptr(unsafe.Pointer(&a.headers[i])), unsafe.Sizeof(a.headers[i])); code != mmSysErrNoError {
			a.cleanupOnError()
			return fmt.Errorf("waveInPrepareHeader[%d] failed: %d", i, code)
		}
		if code, _, _ := procWaveInAddBuffer.Call(hWave, uintptr(unsafe.Pointer(&a.headers[i])), unsafe.Sizeof(a.headers[i])); code != mmSysErrNoError {
			a.cleanupOnError()
			return fmt.Errorf("waveInAddBuffer[%d] failed: %d", i, code)
		}
	}

	if code, _, _ := procWaveInStart.Call(hWave); code != mmSysErrNoError {
		a.cleanupOnError()
		return fmt.Errorf("waveInStart failed: %d", code)
	}

	a.mu.Lock()
	a.vadWarmupLeft = vadWarmupChunks
	a.mu.Unlock()
	a.stopCh = make(chan struct{})
	a.doneCh = make(chan struct{})
	a.running.Store(true)
	go a.readLoop()
	return nil
}

func (a *AudioRecorder) cleanupOnError() {
	if a.hWaveIn != 0 {
		_, _, _ = procWaveInReset.Call(a.hWaveIn)
		for i := 0; i < numWaveBuffers; i++ {
			if a.headers[i].dwFlags&whdrPrepared != 0 {
				_, _, _ = procWaveInUnprepareHeader.Call(a.hWaveIn, uintptr(unsafe.Pointer(&a.headers[i])), unsafe.Sizeof(a.headers[i]))
			}
		}
		_, _, _ = procWaveInClose.Call(a.hWaveIn)
		a.hWaveIn = 0
	}
	a.pinner.Unpin()
	if a.hEvent != 0 {
		_ = windows.CloseHandle(a.hEvent)
		a.hEvent = 0
	}
}

// Stop halts recording, drains WinMM buffers, unpins memory, and closes handles safely.
func (a *AudioRecorder) Stop() {
	if !a.running.Swap(false) {
		return
	}
	close(a.stopCh)
	if a.hEvent != 0 {
		_ = windows.SetEvent(a.hEvent)
	}
	<-a.doneCh
	a.cleanupOnError()
}

// SampleRate returns the negotiated hardware input sample rate.
func (a *AudioRecorder) SampleRate() int { return a.sampleRate }

// Channels returns the negotiated hardware channel count.
func (a *AudioRecorder) Channels() int { return a.channels }

// BeginPTT starts a new recording session (prepended with 250 ms pre-roll) and returns its session ID.
func (a *AudioRecorder) BeginPTT() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sessionID++
	a.captured = make([]int16, 0, targetSampleRate*4)
	a.captured = append(a.captured, a.preRoll...)
	a.recording = true
	return a.sessionID
}

// quietPTTEnd returns true only after a strong speech signal followed by sustained quiet
// and at least one fresh WinMM buffer after F9 release. Faint speech, stalled mic, or
// trailing syllables keep the full configured postRollMs safety budget.
func quietPTTEnd(pcm []int16, atRelease int) bool {
	const block = targetSampleRate * chunkMs / 1000
	const quietSamples = 4 * block
	if atRelease < 0 || len(pcm)-atRelease < block || len(pcm) <= quietSamples {
		return false
	}
	split := len(pcm) - quietSamples
	return PeakPCM16(pcm[split:]) <= 0.003 && PeakPCM16(pcm[:split]) >= 0.025
}

// EndPTT treats postRollMs as an upper bound (shortening to ~80 ms on clear trailing silence)
// and finalizes ONLY if sessionID is still active. Returns (wavBytes, durationSec, rawPeak, err).
func (a *AudioRecorder) EndPTT(sessionID uint64, postRollMs int) ([]byte, float64, float64, error) {
	const probeMs = 2 * chunkMs
	if postRollMs > probeMs {
		a.mu.Lock()
		atRelease := len(a.captured)
		a.mu.Unlock()
		time.Sleep(probeMs * time.Millisecond)
		a.mu.Lock()
		short := a.sessionID == sessionID && quietPTTEnd(a.captured, atRelease)
		a.mu.Unlock()
		postRollMs -= probeMs
		if short {
			postRollMs = 0
		}
	}
	if postRollMs > 0 {
		time.Sleep(time.Duration(postRollMs) * time.Millisecond)
	}
	a.mu.Lock()
	if a.sessionID != sessionID {
		a.mu.Unlock()
		return nil, 0, 0, errors.New("aufnahme durch neue Eingabe ersetzt")
	}
	a.recording = false
	samples := make([]int16, len(a.captured))
	copy(samples, a.captured)
	a.captured = nil
	a.mu.Unlock()

	if len(samples) < targetSampleRate/5 { // < 200 ms
		return nil, 0, 0, errors.New("aufnahme zu kurz (< 200 ms)")
	}
	HighPass85Hz(samples)
	rawPeak := PeakPCM16(samples)
	durSec := float64(len(samples)) / float64(targetSampleRate)
	if rawPeak < 0.0025 {
		return nil, durSec, rawPeak, errors.New("kein sprachsignal erkannt (stille)")
	}
	trimmed := TrimSilencePCM16(samples, math.Min(0.012, rawPeak*0.20), targetSampleRate*120/1000)
	if len(trimmed) >= targetSampleRate/5 {
		samples = trimmed
		durSec = float64(len(samples)) / float64(targetSampleRate)
	}
	NormalizePCM16(samples)
	return EncodeWAV16kMono(samples), durSec, rawPeak, nil
}

// LastRMS returns the latest normalized input RMS level [0..1] for diagnostics.
func (a *AudioRecorder) LastRMS() float64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.lastRMS
}

func (a *AudioRecorder) readLoop() {
	defer close(a.doneCh)
	for {
		select {
		case <-a.stopCh:
			return
		default:
		}
		_, _ = windows.WaitForSingleObject(a.hEvent, 100)
		if !a.running.Load() {
			return
		}
		// Consume completed WinMM buffers strictly in circular FIFO submission order.
		for checked := 0; checked < numWaveBuffers; checked++ {
			hdr := &a.headers[a.nextBuf]
			if hdr.dwFlags&whdrDone == 0 {
				break
			}
			idx := a.nextBuf
			a.nextBuf = (a.nextBuf + 1) % numWaveBuffers
			nBytes := int(hdr.dwBytesRecorded)
			if nBytes > 0 && nBytes <= len(a.buffers[idx]) {
				mono16k := convertTo16kMono(a.buffers[idx][:nBytes], a.sampleRate, a.channels)
				a.ingestSamples(mono16k)
			}
			hdr.dwFlags &^= whdrDone
			hdr.dwBytesRecorded = 0
			if a.running.Load() {
				_, _, _ = procWaveInAddBuffer.Call(a.hWaveIn, uintptr(unsafe.Pointer(hdr)), unsafe.Sizeof(*hdr))
			}
		}
	}
}

func (a *AudioRecorder) ingestSamples(samples []int16) {
	if len(samples) == 0 {
		return
	}
	var sumSq float64
	for _, s := range samples {
		f := float64(s) / 32768.0
		sumSq += f * f
	}
	rms := math.Sqrt(sumSq / float64(len(samples)))

	a.mu.Lock()
	a.lastRMS = rms

	// Feed continuous 80ms PCM16 chunks (with live 85Hz high-pass + 2.5x clean mic boost for quiet laptop arrays)
	if a.streamEnabled.Load() && !a.recording {
		const alpha = 0.967
		const streamGain = 2.6
		for _, s := range samples {
			x := float64(s)
			y := alpha * (a.hpPrevY + x - a.hpPrevX)
			a.hpPrevX = x
			a.hpPrevY = y
			v := y * streamGain
			if v > 32767 {
				v = 32767
			} else if v < -32768 {
				v = -32768
			}
			a.streamAccum = append(a.streamAccum, int16(math.Round(v)))
		}
		const chunkSamples = targetSampleRate * 80 / 1000 // 1280 samples = 80 ms = 2560 bytes
		for len(a.streamAccum) >= chunkSamples {
			out := make([]byte, chunkSamples*2)
			for i := 0; i < chunkSamples; i++ {
				binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(a.streamAccum[i]))
			}
			a.streamAccum = append(a.streamAccum[:0], a.streamAccum[chunkSamples:]...)
			select {
			case a.streamPCM <- out:
			default:
			}
		}
	}

	if a.recording {
		// PTT overrides VAD
		a.vadActive = false
		a.vadBuf = nil
		rem := maxCaptureSamples - len(a.captured)
		if rem > 0 {
			if len(samples) > rem {
				samples = samples[:rem]
			}
			a.captured = append(a.captured, samples...)
		}
		a.mu.Unlock()
		return
	}

	var emitSamples []int16
	if a.wakeVADEnabled {
		// Compute chunk RMS after stripping DC mean so laptop fan offset doesn't false-trigger VAD.
		var mean float64
		for _, s := range samples {
			mean += float64(s)
		}
		mean /= float64(len(samples))
		var acSq float64
		for _, s := range samples {
			d := (float64(s) - mean) / 32768.0
			acSq += d * d
		}
		acRMS := math.Sqrt(acSq / float64(len(samples)))

		// Calibrate noise floor silently during the first ~720 ms after waveInStart (drops mic-init click).
		if a.vadWarmupLeft > 0 {
			a.vadWarmupLeft--
			a.vadNoiseFloor = a.vadNoiseFloor*0.85 + acRMS*0.15
			if a.vadNoiseFloor < 0.001 {
				a.vadNoiseFloor = 0.001
			} else if a.vadNoiseFloor > 0.015 {
				a.vadNoiseFloor = 0.015
			}
		} else {
			// Adaptive near-field laptop mic VAD: hears speaker at laptop (~Peak 0.020), rejects distant room chatter.
			thresh := math.Max(0.0042, a.vadNoiseFloor*2.5)
			if !a.vadActive {
				if acRMS >= thresh {
					a.vadSpeechRun++
					if a.vadSpeechRun >= vadOnsetChunks {
						a.vadActive = true
						a.vadTotalSpeech = a.vadSpeechRun
						a.vadSilenceRun = 0
						a.vadBuf = make([]int16, 0, targetSampleRate*4)
						a.vadBuf = append(a.vadBuf, a.preRoll...)
						a.vadBuf = append(a.vadBuf, samples...)
					}
				} else {
					a.vadSpeechRun = 0
					// Slow EMA tracking of ambient room noise floor
					a.vadNoiseFloor = a.vadNoiseFloor*0.96 + acRMS*0.04
					if a.vadNoiseFloor < 0.001 {
						a.vadNoiseFloor = 0.001
					} else if a.vadNoiseFloor > 0.015 {
						a.vadNoiseFloor = 0.015
					}
				}
			} else {
				a.vadBuf = append(a.vadBuf, samples...)
				if acRMS < thresh*0.72 {
					a.vadSilenceRun++
				} else {
					a.vadSilenceRun = 0
					a.vadTotalSpeech++
				}
				if a.vadSilenceRun >= vadSilenceChunks || len(a.vadBuf) >= maxCaptureSamples {
					if a.vadTotalSpeech >= vadMinSpeechChunks {
						emitSamples = a.vadBuf
					}
					a.vadBuf = nil
					a.vadActive = false
					a.vadSpeechRun = 0
					a.vadTotalSpeech = 0
					a.vadSilenceRun = 0
				}
			}
		}
	}

	a.preRoll = append(a.preRoll, samples...)
	if len(a.preRoll) > preRollSamples {
		a.preRoll = append(a.preRoll[:0], a.preRoll[len(a.preRoll)-preRollSamples:]...)
	}
	a.mu.Unlock()

	if len(emitSamples) >= targetSampleRate/3 { // >= 333 ms
		HighPass85Hz(emitSamples)
		rawPeak := PeakPCM16(emitSamples)
		if rawPeak >= 0.009 {
			trimmed := TrimSilencePCM16(emitSamples, math.Min(0.012, rawPeak*0.20), targetSampleRate*120/1000)
			if len(trimmed) >= targetSampleRate/4 {
				emitSamples = trimmed
			}
			NormalizePCM16(emitSamples)
			u := Utterance{
				WAV:     EncodeWAV16kMono(emitSamples),
				DurSec:  float64(len(emitSamples)) / float64(targetSampleRate),
				RawPeak: rawPeak,
			}
			select {
			case a.utterances <- u:
			default:
			}
		}
	}
}

func convertTo16kMono(raw []byte, srcRate, srcChannels int) []int16 {
	if srcChannels < 1 {
		srcChannels = 1
	}
	frameBytes := srcChannels * 2
	nFrames := len(raw) / frameBytes
	if nFrames == 0 {
		return nil
	}

	// Use Channel 0 only on stereo/multi-channel laptop mic arrays to prevent L+R phase
	// cancellation (comb filtering) on high-frequency German consonants (f, s, ch, k, ö).
	mono := make([]int16, nFrames)
	for i := 0; i < nFrames; i++ {
		base := i * frameBytes
		mono[i] = int16(binary.LittleEndian.Uint16(raw[base : base+2]))
	}

	if srcRate == targetSampleRate {
		return mono
	}
	// Exact integer 3:1 anti-aliased boxcar decimation for 48 kHz -> 16 kHz (no high-frequency aliasing).
	if srcRate == targetSampleRate*3 {
		outLen := nFrames / 3
		if outLen <= 0 {
			return nil
		}
		out := make([]int16, outLen)
		for i := 0; i < outLen; i++ {
			b := i * 3
			sum := int32(mono[b]) + int32(mono[b+1]) + int32(mono[b+2])
			out[i] = int16(sum / 3)
		}
		return out
	}
	// Box-averaged resample for other rates (e.g. 44.1 kHz -> 16 kHz).
	outLen := int(int64(nFrames) * targetSampleRate / int64(srcRate))
	if outLen <= 0 {
		return nil
	}
	out := make([]int16, outLen)
	step := float64(nFrames) / float64(outLen)
	for i := 0; i < outLen; i++ {
		s0 := int(float64(i) * step)
		s1 := int(float64(i+1) * step)
		if s1 <= s0 {
			s1 = s0 + 1
		}
		if s1 > nFrames {
			s1 = nFrames
		}
		var sum int32
		for k := s0; k < s1; k++ {
			sum += int32(mono[k])
		}
		out[i] = int16(sum / int32(s1-s0))
	}
	return out
}

// HighPass85Hz removes DC offset and low-frequency laptop fan rumble (< 85 Hz) at 16 kHz.
func HighPass85Hz(samples []int16) {
	if len(samples) < 2 {
		return
	}
	const alpha = 0.967 // rc = 1/(2*pi*85), alpha = rc / (rc + 1/16000)
	var prevX, prevY float64
	for i, s := range samples {
		x := float64(s)
		y := alpha * (prevY + x - prevX)
		prevX = x
		prevY = y
		if y > 32767 {
			y = 32767
		} else if y < -32768 {
			y = -32768
		}
		samples[i] = int16(math.Round(y))
	}
}

// PeakPCM16 returns the maximum absolute sample amplitude in [0..1].
func PeakPCM16(samples []int16) float64 {
	var maxAbs int32
	for _, s := range samples {
		v := int32(s)
		if v < 0 {
			v = -v
		}
		if v > maxAbs {
			maxAbs = v
		}
	}
	return float64(maxAbs) / 32768.0
}

// TrimSilencePCM16 strips leading and trailing silence below relThreshold*peak while keeping padSamples around speech.
func TrimSilencePCM16(samples []int16, relThreshold float64, padSamples int) []int16 {
	peak := PeakPCM16(samples)
	if peak <= 0 {
		return samples
	}
	thresh := int32(math.Max(220.0, peak*32768.0*relThreshold))
	first, last := -1, -1
	for i, s := range samples {
		v := int32(s)
		if v < 0 {
			v = -v
		}
		if v >= thresh {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 || last < first {
		return samples
	}
	s0 := first - padSamples
	if s0 < 0 {
		s0 = 0
	}
	s1 := last + padSamples + 1
	if s1 > len(samples) {
		s1 = len(samples)
	}
	out := make([]int16, s1-s0)
	copy(out, samples[s0:s1])
	return out
}

// NormalizePCM16 applies gentle peak auto-gain (up to 10x, target 0.72 full-scale) and returns raw peak [0..1].
func NormalizePCM16(samples []int16) float64 {
	rawPeak := PeakPCM16(samples)
	if rawPeak < 0.004 || rawPeak >= 0.65 {
		return rawPeak
	}
	gain := 0.72 / rawPeak
	if gain > 10.0 {
		gain = 10.0
	}
	for i, s := range samples {
		v := float64(s) * gain
		if v > 32767 {
			v = 32767
		} else if v < -32768 {
			v = -32768
		}
		samples[i] = int16(math.Round(v))
	}
	return rawPeak
}

// EncodeWAV16kMono wraps 16 kHz mono signed 16-bit PCM samples in a RIFF/WAVE header.
func EncodeWAV16kMono(samples []int16) []byte {
	dataLen := uint32(len(samples) * 2)
	buf := make([]byte, 44+dataLen)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36+dataLen)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], waveFormatPCM)
	binary.LittleEndian.PutUint16(buf[22:24], 1)
	binary.LittleEndian.PutUint32(buf[24:28], targetSampleRate)
	binary.LittleEndian.PutUint32(buf[28:32], targetSampleRate*2)
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], dataLen)
	for i, s := range samples {
		binary.LittleEndian.PutUint16(buf[44+i*2:46+i*2], uint16(s))
	}
	return buf
}
