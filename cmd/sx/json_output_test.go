package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestJSONOutputChunks(t *testing.T) {
	input := strings.Repeat("x", outputChunkSize-1) + "€\n\"<&" + string([]byte{0xff, 0xc3})
	var c outputChunks
	for _, b := range []byte(input) {
		if _, err := c.Write([]byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := writeJSONResult(&out, &runResult{Host: "web", Exit: 3, DurationMs: 20, Truncated: true, outData: &c}, false); err != nil {
		t.Fatal(err)
	}
	var result runResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	var text string
	if err := json.Unmarshal(want, &text); err != nil {
		t.Fatal(err)
	}
	if result.Stdout != text || result.Stderr != "" || result.Exit != 3 || !result.Truncated {
		t.Fatal("encoded result differs")
	}
	for _, part := range c.parts {
		if cap(part) > outputChunkSize {
			t.Fatalf("chunk capacity %d", cap(part))
		}
	}
}

type failingOutput struct{}

func (failingOutput) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestJSONOutputWriteError(t *testing.T) {
	if err := writeJSONResult(failingOutput{}, &runResult{}, false); err == nil {
		t.Fatal("missing write error")
	}
}

func TestJSONResultStopsAtFirstError(t *testing.T) {
	check := func(r runResult, pretty bool) {
		t.Helper()
		var count previewWriter
		if err := writeJSONResult(&count, &r, pretty); err != nil || count.writes == 0 {
			t.Fatalf("initial write: %d writes, error %v", count.writes, err)
		}
		for i := 1; i <= count.writes; i++ {
			w := &previewWriter{failAt: i}
			if err := writeJSONResult(w, &r, pretty); err != io.ErrClosedPipe || w.writes != i {
				t.Fatalf("exit %d, pretty %t, fail at %d: got %d writes, error %v", r.Exit, pretty, i, w.writes, err)
			}
		}
	}
	var out outputChunks
	_, _ = out.Write(bytes.Repeat([]byte("x"), outputChunkSize+1))
	for _, pretty := range []bool{false, true} {
		check(runResult{
			Host: "web", Exit: 124, outData: &out, Stderr: "error", TimedOut: true, Truncated: true,
			Error: "timed out", ErrorKind: "timeout", Stage: "run",
		}, pretty)
		check(runResult{
			hosts: []string{"a", "b"}, Exit: 255, ErrorKind: "ssh_or_remote_exit", Stage: "ssh", SSHHint: "auth_failed",
		}, pretty)
	}
}

func TestJSONStringMatchesJSONEncoder(t *testing.T) {
	allBytes := make([]byte, 256)
	for i := range allBytes {
		allBytes[i] = byte(i)
	}
	for _, input := range []string{
		string(bytes.Repeat(allBytes, 300)),
		strings.Repeat("a", outputChunkSize-1) + "€\u2028\u2029<>&",
		strings.Repeat("x", outputChunkSize-2) + string([]byte{0xf0, 0x9f, 0xff, 0x80}),
	} {
		var chunks outputChunks
		_, _ = chunks.Write([]byte(input))
		var got bytes.Buffer
		if err := writeJSONString(&got, &chunks, ""); err != nil {
			t.Fatal(err)
		}
		want, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		var actual, expected string
		if err := json.Unmarshal(got.Bytes(), &actual); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(want, &expected); err != nil {
			t.Fatal(err)
		}
		if actual != expected || (utf8.ValidString(input) && !bytes.Equal(got.Bytes(), want)) {
			t.Fatal("JSON string differs from encoding/json")
		}
	}
}

func TestJSONResultsMatchOriginalFormat(t *testing.T) {
	original := []runResult{
		{Host: "empty", Exit: 0, Stdout: "", Stderr: "", DurationMs: 0},
		{Host: "web", Exit: 124, Stdout: strings.Repeat("x", outputChunkSize-1) + "€\n\t<>&\"", Stderr: "error\r\n", DurationMs: 123, TimedOut: true, Truncated: true, Error: "timed out: \"é\""},
		{Host: "fail", Exit: 2, Stdout: "value", Stderr: "", DurationMs: 2, Error: "failure", ErrorKind: "prepare_failed", Stage: "prepare"},
	}
	results := append([]runResult(nil), original...)
	var ndjsonGot, ndjsonWant bytes.Buffer
	for i := range results {
		var out, stderr outputChunks
		_, _ = out.Write([]byte(results[i].Stdout))
		_, _ = stderr.Write([]byte(results[i].Stderr))
		results[i].outData, results[i].errData = &out, &stderr
		if err := writeJSONResult(&ndjsonGot, &results[i], false); err != nil {
			t.Fatal(err)
		}
		ndjsonGot.WriteByte('\n')
		if err := json.NewEncoder(&ndjsonWant).Encode(original[i]); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(ndjsonGot.Bytes(), ndjsonWant.Bytes()) {
		t.Fatal("NDJSON differs from encoding/json")
	}
	var got, want bytes.Buffer
	enc := json.NewEncoder(&want)
	enc.SetIndent("", "  ")
	if err := enc.Encode(original); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONResults(&got, results); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), want.Bytes()) {
		t.Fatal("indented array differs from encoding/json")
	}
	got.Reset()
	want.Reset()
	if err := writeJSONResults(&got, []runResult{}); err != nil {
		t.Fatal(err)
	}
	enc = json.NewEncoder(&want)
	enc.SetIndent("", "  ")
	if err := enc.Encode([]runResult{}); err != nil || !bytes.Equal(got.Bytes(), want.Bytes()) {
		t.Fatal("empty array differs from encoding/json")
	}
}
