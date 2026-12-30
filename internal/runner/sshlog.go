package runner

import (
	"bufio"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

// AuthLogArgs makes ssh write its log to path at a level that reports a
// successful authentication ("Authenticated to ...").
func AuthLogArgs(path string) []string {
	return []string{"-E", path, "-o", "LogLevel=VERBOSE"}
}

// CanWatchAuth reports whether opts leave ssh logging alone, so AuthLogArgs
// may be added without changing what the user asked for.
func CanWatchAuth(opts []string) bool {
	for i, o := range opts {
		if !strings.HasPrefix(o, "-") {
			continue
		}
		for j := 1; j < len(o); j++ {
			if strings.IndexByte("vqEy", o[j]) >= 0 {
				return false
			}
			if strings.IndexByte(sshArgOpts, o[j]) < 0 {
				continue
			}
			val := o[j+1:]
			if val == "" && i+1 < len(opts) {
				val = opts[i+1]
			}
			if o[j] == 'o' && strings.HasPrefix(strings.ToLower(val), "loglevel") {
				return false
			}
			break
		}
	}
	return true
}

// verboseOnly lists lines that only appear because of LogLevel=VERBOSE, i.e.
// ssh's logit()/error() output (always printed, default LogLevel=INFO) is
// never hidden, only its verbose()/do_log2(SYSLOG_LEVEL_VERBOSE) output is.
// Prefixes are taken from the exact format strings in OpenSSH's own source:
//   - sshconnect2.c, sshconnect.c: "Authenticated to ", "Authenticating to "
//   - clientloop.c: "Transferred: ", "Bytes per second: "
//   - clientloop.c update_known_hosts() (UpdateHostKeys): "Learned new
//     hostkey: ", "Deprecating obsolete hostkey: "
//   - hostfile.c hostfile_replace_entries(): "Adding new key for ",
//     "Fixing match (hostname) for ", "Fixing match (address) for "
var verboseOnly = []string{
	"Authenticated to ",
	"Authenticating to ",
	"Transferred: ",
	"Bytes per second: ",
	"Learned new hostkey: ",
	"Deprecating obsolete hostkey: ",
	"Adding new key for ",
	"Fixing match (hostname) for ",
	"Fixing match (address) for ",
}

const pollBusy = 100 * time.Millisecond

// pollBusyFor is how long lines are expected to keep coming after the login
// and pollQuiet the interval after that; tests shorten them.
var (
	pollBusyFor = 2 * time.Second
	pollQuiet   = time.Second
)

// pollAfter waits for the next look at the log; tests replace it.
var pollAfter = time.After

// LogWatcher follows an ssh -E log file.
type LogWatcher struct {
	done chan struct{}
	wg   sync.WaitGroup
}

// WatchLog forwards new lines of the ssh log at path to w, hiding the lines
// added by AuthLogArgs, and calls onAuth once with the "Authenticated to"
// line when ssh reports authentication.
func WatchLog(path string, w io.Writer, onAuth func(line string)) *LogWatcher {
	lw := &LogWatcher{done: make(chan struct{})}
	lw.wg.Add(1)
	go func() {
		defer lw.wg.Done()
		f, err := os.Open(path)
		if err != nil {
			return
		}
		defer f.Close()
		r := bufio.NewReader(f)
		var partial string
		output := logOutput{w: w, onAuth: onAuth}
		final := false
		for {
			line, err := r.ReadString('\n')
			partial += line
			if err == nil {
				l := strings.TrimRight(partial, "\r\n")
				partial = ""
				output.writeLine(l)
				continue
			}
			if final {
				if partial != "" {
					_, _ = io.WriteString(w, partial+"\r\n")
				}
				return
			}
			wait := output.pollInterval()
			select {
			case <-lw.done:
				final = true // drain what ssh wrote before exiting
			case <-pollAfter(wait):
			}
		}
	}()
	return lw
}

// Stop reads what is left in the log and stops following it.
func (lw *LogWatcher) Stop() {
	close(lw.done)
	lw.wg.Wait()
}

type logOutput struct {
	w        io.Writer
	onAuth   func(string)
	authed   bool
	authedAt time.Time
}

func (o *logOutput) writeLine(line string) {
	hide := false
	for _, prefix := range verboseOnly {
		if strings.HasPrefix(line, prefix) {
			hide = true
		}
	}
	if strings.HasPrefix(line, "Authenticated to ") && !o.authed {
		o.authed, o.authedAt = true, time.Now()
		o.onAuth(line)
	}
	if !hide {
		_, _ = io.WriteString(o.w, line+"\r\n")
	}
}

// SSH can still emit known-hosts warnings just after login. Poll less often
// once that initial burst has passed.
func (o *logOutput) pollInterval() time.Duration {
	if o.authed && time.Since(o.authedAt) > pollBusyFor {
		return pollQuiet
	}
	return pollBusy
}
