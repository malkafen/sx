// Command screen renders the restore test's 120x36 PTY recording.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/charmbracelet/x/vt"
)

func main() {
	frame, err := render(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(frame)
}

func render(input io.Reader) (string, error) {
	screen := vt.NewEmulator(120, 36)
	// Terminal queries send replies through a synchronous pipe.
	done := make(chan struct{})
	go func() {
		defer close(done)
		io.Copy(io.Discard, screen)
	}()
	_, err := io.Copy(screen, input)
	screen.Close()
	<-done
	return screen.String(), err
}
