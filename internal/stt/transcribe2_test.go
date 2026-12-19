package stt

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func fakeWAV() []byte {
	b := make([]byte, 100)
	copy(b, []byte("RIFF"))
	return b
}

func TestTranscribe2ClientAgainstLocalService(t *testing.T) {
	var gotPath, gotCT string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotCT = r.Header.Get("Content-Type")
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"text":"Öffne Not am Sain"}`)
	}))
	defer srv.Close()

	c := NewTranscribe2Client(Transcribe2Options{BaseURL: srv.URL, Model: "cohere-transcribe-2-nano"})
	res, err := c.Transcribe(context.Background(), fakeWAV())
	if err != nil {
		t.Fatalf("Transcribe: %v", err)
	}
	if res.Text != "Öffne Not am Sain" || res.Provider != "transcribe2-local" {
		t.Fatalf("unerwartetes Ergebnis: %+v", res)
	}
	if gotPath != "/transcribe" || gotCT != "audio/wav" {
		t.Fatalf("falscher Request: %s %s", gotPath, gotCT)
	}
}

func TestTranscribe2ClientHealthAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			fmt.Fprint(w, `{"ok":true}`)
			return
		}
		http.Error(w, "kaputt", http.StatusInternalServerError)
	}))
	defer srv.Close()
	c := NewTranscribe2Client(Transcribe2Options{BaseURL: srv.URL})
	if err := c.Health(context.Background()); err != nil {
		t.Fatalf("Health: %v", err)
	}
	if _, err := c.Transcribe(context.Background(), fakeWAV()); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("HTTP-500 muss als Fehler kommen, war: %v", err)
	}
	if _, err := c.Transcribe(context.Background(), []byte("kurz")); err == nil {
		t.Fatal("zu kurzes WAV muss Fehler geben")
	}
	dead := NewTranscribe2Client(Transcribe2Options{BaseURL: "http://127.0.0.1:1", Timeout: time.Second})
	if _, err := dead.Transcribe(context.Background(), fakeWAV()); err == nil {
		t.Fatal("nicht erreichbarer Dienst muss Fehler geben, kein Fallback")
	}
}

// TestHelperProcess is not a real test: the command adapter test
// re-executes this binary as the STT command.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_STT_HELPER") != "1" {
		return
	}
	_, _ = io.ReadAll(os.Stdin)
	fmt.Print(`{"text":"Prozess Adapter geht"}`)
	os.Exit(0)
}

func TestCommandTranscriber(t *testing.T) {
	ct := &CommandTranscriber{
		Command: os.Args[0],
		Args:    []string{"-test.run=TestHelperProcess"},
		Env:     []string{"GO_STT_HELPER=1"},
	}
	res, err := ct.Transcribe(context.Background(), fakeWAV())
	if err != nil {
		t.Fatalf("CommandTranscriber: %v", err)
	}
	if res.Text != "Prozess Adapter geht" || res.Provider != "transcribe2-process" {
		t.Fatalf("unerwartetes Ergebnis: %+v", res)
	}
}
