package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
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
	if err := writeJSONResult(&out, &runResult{Host: "web", Exit: 3, DurationMs: 20, Truncated: true, outData: &c}); err != nil {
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
	if err := writeJSONResult(failingOutput{}, &runResult{}); err == nil {
		t.Fatal("missing write error")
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
		if !bytes.Equal(got.Bytes(), want) {
			for i := 0; i < len(want) && i < got.Len(); i++ {
				if want[i] != got.Bytes()[i] {
					t.Fatalf("difference at %d: got %q, want %q", i, got.Bytes()[i:min(i+30, got.Len())], want[i:min(i+30, len(want))])
				}
			}
			t.Fatalf("length: got %d, want %d", got.Len(), len(want))
		}
	}
}
