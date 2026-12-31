package server

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestClientPasteOverflowRecord(t *testing.T) {
	var in clientInput
	var out bytes.Buffer
	w := controlInput{&out}
	open := "a" + ansi.BracketedPasteStart
	end := ansi.BracketedPasteEnd
	for _, part := range [][]byte{
		[]byte(open), make([]byte, pasteLimit-len(end)+1), []byte(end[:2]), []byte(end[2:] + "\r"),
	} {
		if err := in.write(w, part); err != nil {
			t.Fatal(err)
		}
	}
	want := CtlInput + hex.EncodeToString([]byte(open)) + "\n" + CtlPasteOverflow + "\n" + CtlInput + "0d\n"
	if out.String() != want {
		t.Fatal("overflow did not replace the entire paste body before Enter")
	}
}

func TestClientPasteCancellationRecord(t *testing.T) {
	var in clientInput
	var out bytes.Buffer
	w := controlInput{&out}
	if err := in.write(w, []byte(ansi.BracketedPasteStart+"discard")); err != nil {
		t.Fatal(err)
	}
	if err := in.reset(w); err != nil {
		t.Fatal(err)
	}
	want := CtlInput + hex.EncodeToString([]byte(ansi.BracketedPasteStart)) + "\n" +
		CtlInput + hex.EncodeToString([]byte(ansi.BracketedPasteEnd)) + "\n"
	if out.String() != want {
		t.Fatal("interrupted paste did not close as an empty paste")
	}
}
