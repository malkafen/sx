package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/malkafen/sx/internal/runner"
)

func TestSharedPipeWithoutReopen(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	defer r.Close()
	if err := w.Chmod(0); err != nil {
		t.Fatal(err)
	}
	_, streams, stop := runContext(io.Discard, w)
	defer stop()
	writer := streams.stderr.(*pipeWriter)
	if writer.file != w {
		// A privileged process can reopen the pipe despite its mode.
		writer = &pipeWriter{file: w, guarded: true, gate: writer.gate, wait: writer.wait, stopWaiting: writer.stopWaiting}
	}
	if !writer.guarded {
		t.Fatal("blocking pipe write has no cancellation guard")
	}
	fillPipe(t, w)
	done := make(chan error, 1)
	go func() {
		_, err := writer.Write([]byte("error"))
		done <- err
	}()
	for end := time.Now().Add(time.Second); len(writer.gate) == 0; {
		if time.Now().After(end) {
			t.Fatal("write did not acquire the gate")
		}
		runtime.Gosched()
	}
	writer.stopWaiting()
	select {
	case err := <-done:
		if !errors.Is(err, runner.ErrOutputInterrupted) {
			t.Fatalf("write: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("still waiting for the reader")
	}
}

func TestPipeReadyAfterGrace(t *testing.T) {
	prev := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(prev)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	_, streams, stop := runContext(w, io.Discard)
	defer stop()
	writer := *streams.stdout.(*pipeWriter)
	writer.file, writer.guarded = w, true
	writer.stopWaiting()
	results := []runResult{{Host: "web1", Exit: 124, TimedOut: true}, {Host: "web2", Stdout: "ok"}}
	var want bytes.Buffer
	if err := writeJSONResults(&want, results); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONResults(&writer, results); err != nil {
		t.Fatalf("ready pipe: %v", err)
	}
	got := make([]byte, want.Len())
	if _, err := io.ReadFull(r, got); err != nil || !bytes.Equal(got, want.Bytes()) {
		t.Fatalf("output %q, %v; want %q", got, err, want.Bytes())
	}
}

func TestRunPipeNextHostInherited(t *testing.T) {
	runPipeNextHost(t, true)
}
