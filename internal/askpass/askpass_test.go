package askpass

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestMain(m *testing.M) {
	if IsClient() { // the client tests run this binary as askpass
		os.Exit(ClientMain(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func TestMatchPrompt(t *testing.T) {
	ok := []string{"deploy@10.0.0.1's password: ", "(deploy@10.0.0.1) Password:"}
	for _, p := range ok {
		if !MatchPrompt(p, "deploy", "10.0.0.1") {
			t.Errorf("should match %q", p)
		}
	}
	bad := []string{"Enter passphrase for key '/k':", "deploy@10.0.0.2's password:", "root@10.0.0.1's password:",
		"Verification code:", "x deploy@10.0.0.1's password:"}
	for _, p := range bad {
		if MatchPrompt(p, "deploy", "10.0.0.1") {
			t.Errorf("should not match %q", p)
		}
	}
}

func TestIsPasswordPrompt(t *testing.T) {
	const hostKey = "Are you sure you want to continue connecting (yes/no/[fingerprint])? "
	for p, want := range map[string]bool{
		"deploy@10.0.0.1's password: ":   true,
		"(deploy@10.0.0.1) Password:":    true,
		"  user@example.com's password:": true,
		"Enter passphrase for key '/k':": false,
		"Verification code:":             false,
		"(user@example.com) Password":    false,
		hostKey:                          false,
	} {
		if got := IsPasswordPrompt(p); got != want {
			t.Errorf("IsPasswordPrompt(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestStartLongRuntimePath(t *testing.T) {
	t.Setenv("HOME", filepath.Join(t.TempDir(), strings.Repeat("h", 120)))
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("XDG_CACHE_HOME", "")
	if len(filepath.Join(paths.RuntimeDir(), "askpass-123456789", "s")) <= 103 {
		t.Fatal("test runtime path is not long enough")
	}
	s, err := Start(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if filepath.Dir(s.dir) != os.TempDir() {
		t.Errorf("socket directory %q is not under the temporary directory", s.dir)
	}
	if len(s.sock) > 103 {
		t.Errorf("socket path is too long: %d bytes", len(s.sock))
	}
	info, err := os.Stat(s.dir)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("socket directory mode: %v, %v", info, err)
	}
	s.Close()
	if _, err := os.Stat(s.dir); !os.IsNotExist(err) {
		t.Errorf("socket directory remains after Close: %v", err)
	}
}

func TestStartShortRuntimePath(t *testing.T) {
	runtime := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	if len(filepath.Join(paths.RuntimeDir(), "askpass-123456789", "s")) > 103 {
		t.Skip("test runtime directory exceeds the portable socket path limit")
	}
	s, err := Start(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if filepath.Dir(s.dir) != paths.RuntimeDir() {
		t.Errorf("socket directory %q is outside runtime directory", s.dir)
	}
}

// start runs a server in a private runtime directory and points the client
// side of this process (ask, ClientMain) at it.
func start(t *testing.T, creds []Cred, ask AskFunc) *Server {
	t.Helper()
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	s, err := Start(creds, ask)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	t.Setenv(EnvSock, s.sock)
	t.Setenv(EnvToken, s.token)
	return s
}

// recorder is an AskFunc that answers every prompt the same way and keeps
// the prompts it got.
type recorder struct {
	mu          sync.Mutex
	got         []Prompt
	answer      string
	ok, handled bool
}

func (r *recorder) ask(p Prompt) (string, bool, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, p)
	return r.answer, r.ok, r.handled
}

func (r *recorder) set(answer string, ok, handled bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.answer, r.ok, r.handled = answer, ok, handled
}

func (r *recorder) prompts() []Prompt {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Prompt(nil), r.got...)
}

func TestEnv(t *testing.T) {
	s := start(t, nil, nil)
	env := strings.Join(s.Env("/usr/local/bin/sx"), "\n")
	for _, want := range []string{
		"SSH_ASKPASS=/usr/local/bin/sx",
		"SSH_ASKPASS_REQUIRE=force",
		EnvSock + "=" + s.sock,
		EnvToken + "=" + s.token,
	} {
		if !strings.Contains(env+"\n", want+"\n") {
			t.Errorf("env lacks %q:\n%s", want, env)
		}
	}
	if len(s.token) != 64 {
		t.Errorf("token %q: want 32 random bytes in hex", s.token)
	}
	if !IsClient() {
		t.Error("IsClient is false with the socket and the token set")
	}
	t.Setenv(EnvToken, "")
	if IsClient() {
		t.Error("IsClient is true without a token")
	}
}

func TestStoredPasswordOnce(t *testing.T) {
	r := &recorder{answer: "typed", ok: true, handled: true}
	s := start(t, []Cred{
		{User: "deploy", HostName: "192.0.2.10", Password: "pw-web1"},
		{User: "deploy", HostName: "192.0.2.11", Password: "pw-db1"},
	}, r.ask)

	resp, ok := ask("deploy@192.0.2.10's password: ", "")
	if !ok || !resp.Found || resp.Answer != "pw-web1" {
		t.Fatalf("first prompt: %+v %v", resp, ok)
	}
	resp, ok = ask("(deploy@192.0.2.11) Password:", "")
	if !ok || !resp.Found || resp.Answer != "pw-db1" {
		t.Fatalf("keyboard-interactive prompt: %+v %v", resp, ok)
	}
	if n := s.Answered(); n != 2 {
		t.Fatalf("Answered = %d, want 2", n)
	}
	if len(r.prompts()) != 0 {
		t.Fatalf("stored passwords went to the human: %v", r.prompts())
	}

	resp, ok = ask("deploy@192.0.2.10's password: ", "")
	if !ok || !resp.Found || resp.Answer != "typed" {
		t.Fatalf("retry: %+v %v", resp, ok)
	}
	if n := s.Answered(); n != 2 {
		t.Fatalf("Answered after the retry = %d, want 2", n)
	}
	if got := r.prompts(); len(got) != 1 || got[0].Text != "deploy@192.0.2.10's password: " || got[0].Kind != "" {
		t.Fatalf("retry prompt: %+v", got)
	}
	if s.Typed() != "typed" {
		t.Fatalf("Typed = %q", s.Typed())
	}
}

func TestStoredPasswordPerSSHProcess(t *testing.T) {
	r := &recorder{answer: "typed", ok: true, handled: true}
	s := start(t, []Cred{{User: "deploy", HostName: "192.0.2.10", Password: "stored"}}, r.ask)
	const keyboard = "(deploy@192.0.2.10) Password:"
	const password = "deploy@192.0.2.10's password: "

	// ask runs here and client runs in a child, so they have different parents.
	if resp, ok := ask(keyboard, ""); !ok || resp.Answer != "stored" {
		t.Fatalf("first login: %+v %v", resp, ok)
	}
	if out, _, code := client(t, keyboard, ""); code != 0 || out != "stored\n" {
		t.Fatalf("second login: exit %d, output %q", code, out)
	}
	if resp, ok := ask(password, ""); !ok || resp.Answer != "typed" {
		t.Fatalf("first login retry: %+v %v", resp, ok)
	}
	r.set("", false, true)
	if out, _, code := client(t, password, ""); code != 1 || out != "" {
		t.Fatalf("second login retry: exit %d, output %q", code, out)
	}
	if s.Answered() != 2 || s.Typed() != "typed" || len(r.prompts()) != 2 {
		t.Fatalf("answered %d, typed %q, prompts %v", s.Answered(), s.Typed(), r.prompts())
	}
}

func TestStoredPasswordsWithIdenticalPrompts(t *testing.T) {
	r := &recorder{answer: "typed", ok: true, handled: true}
	s := start(t, []Cred{
		{User: "deploy", HostName: "192.0.2.10", Password: "jump"},
		{User: "deploy", HostName: "192.0.2.10", Password: "target"},
	}, r.ask)
	for _, tc := range []struct {
		pid  int
		want string
	}{
		{101, "jump"},
		{102, "target"},
		{102, "typed"},
		{103, "jump"},
		{104, "target"},
	} {
		c, err := net.Dial("unix", s.sock)
		if err != nil {
			t.Fatal(err)
		}
		req := request{Token: s.token, ParentPID: tc.pid, Prompt: "deploy@192.0.2.10's password: "}
		if err := json.NewEncoder(c).Encode(req); err != nil {
			c.Close()
			t.Fatal(err)
		}
		var resp response
		err = json.NewDecoder(c).Decode(&resp)
		c.Close()
		if err != nil || !resp.Found || resp.Answer != tc.want {
			t.Errorf("pid %d: got %+v, %v, want %q", tc.pid, resp, err, tc.want)
		}
	}
	if s.Answered() != 4 || s.Typed() != "typed" || len(r.prompts()) != 1 {
		t.Fatalf("answered %d, typed %q, prompts %v", s.Answered(), s.Typed(), r.prompts())
	}
}

// TestStoredPasswordNotForOtherPrompts: a stored password never answers a
// prompt that is not its own login prompt.
func TestStoredPasswordNotForOtherPrompts(t *testing.T) {
	r := &recorder{handled: true}
	s := start(t, []Cred{{User: "deploy", HostName: "192.0.2.10", Password: "secret"}}, r.ask)
	for _, c := range []struct{ text, kind string }{
		{"deploy@192.0.2.10's password: ", "confirm"},
		{"deploy@192.0.2.10's password: ", "none"},
		{"root@192.0.2.10's password: ", ""},
		{"deploy@192.0.2.12's password: ", ""},
		{"Enter passphrase for key '/home/user/.ssh/id_ed25519': ", ""},
	} {
		resp, ok := ask(c.text, c.kind)
		if !ok || resp.Found || resp.Answer != "" || !resp.Deny {
			t.Errorf("%q (%q): %+v %v", c.text, c.kind, resp, ok)
		}
	}
	if n := s.Answered(); n != 0 {
		t.Fatalf("Answered = %d", n)
	}
	if got := r.prompts(); len(got) != 5 || got[0].Kind != "confirm" || got[1].Kind != "none" {
		t.Fatalf("prompts given to the human: %+v", got)
	}
}

func TestStoredPasswordConcurrent(t *testing.T) {
	r := &recorder{handled: true}
	s := start(t, []Cred{{User: "deploy", HostName: "192.0.2.10", Password: "secret"}}, r.ask)
	const n = 16
	var wg sync.WaitGroup
	answers := make(chan response, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, ok := ask("deploy@192.0.2.10's password: ", "")
			if !ok {
				t.Error("no answer")
			}
			answers <- resp
		}()
	}
	wg.Wait()
	close(answers)
	found := 0
	for a := range answers {
		if a.Found {
			found++
			if a.Answer != "secret" {
				t.Errorf("answer %q", a.Answer)
			}
		} else if !a.Deny {
			t.Errorf("neither answered nor refused: %+v", a)
		}
	}
	if found != 1 || s.Answered() != 1 || len(r.prompts()) != n-1 {
		t.Fatalf("found %d, Answered %d, asked %d: the password must be sent once", found, s.Answered(), len(r.prompts()))
	}
}

func TestAskAnswers(t *testing.T) {
	cases := []struct {
		name, text, kind string
		answer           string
		ok, handled      bool
		want             response
		typed            string
	}{
		{name: "typed password", text: "deploy@192.0.2.10's password: ",
			answer: "pw", ok: true, handled: true, want: response{Answer: "pw", Found: true}, typed: "pw"},
		{name: "host key", text: "Are you sure you want to continue connecting (yes/no/[fingerprint])? ",
			answer: "yes", ok: true, handled: true, want: response{Answer: "yes", Found: true}},
		{name: "passphrase", text: "Enter passphrase for key '/k': ",
			answer: "phrase", ok: true, handled: true, want: response{Answer: "phrase", Found: true}},
		{name: "confirm", text: "Allow use of key /k?", kind: "confirm",
			ok: true, handled: true, want: response{Found: true}},
		{name: "refused", text: "deploy@192.0.2.10's password: ",
			answer: "ignored", handled: true, want: response{Deny: true}},
		{name: "terminal", text: "deploy@192.0.2.10's password: ",
			answer: "ignored", ok: true, want: response{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := &recorder{answer: c.answer, ok: c.ok, handled: c.handled}
			s := start(t, nil, r.ask)
			resp, ok := ask(c.text, c.kind)
			if !ok || resp != c.want {
				t.Fatalf("got %+v %v, want %+v", resp, ok, c.want)
			}
			if got := r.prompts(); len(got) != 1 || got[0] != (Prompt{Text: c.text, Kind: c.kind}) {
				t.Fatalf("prompt given to the handler: %+v", got)
			}
			if s.Typed() != c.typed {
				t.Fatalf("Typed = %q, want %q", s.Typed(), c.typed)
			}
		})
	}
}

func TestNoAskHandler(t *testing.T) {
	s := start(t, nil, nil)
	resp, ok := ask("deploy@192.0.2.10's password: ", "")
	if !ok || resp != (response{}) {
		t.Fatalf("got %+v %v: without a handler the prompt goes to the terminal", resp, ok)
	}
	if s.Typed() != "" || s.Answered() != 0 {
		t.Fatal("nothing was answered")
	}
}

// TestBadToken: a client without the token gets nothing, and its prompt
// reaches neither the stored passwords nor the human.
func TestBadToken(t *testing.T) {
	r := &recorder{answer: "x", ok: true, handled: true}
	s := start(t, []Cred{{User: "deploy", HostName: "192.0.2.10", Password: "secret"}}, r.ask)
	for _, tok := range []string{"", "00", strings.Repeat("0", len(s.token))} {
		t.Setenv(EnvToken, tok)
		if resp, ok := ask("deploy@192.0.2.10's password: ", ""); ok {
			t.Errorf("token %q: answered %+v", tok, resp)
		}
	}
	if s.Answered() != 0 || len(r.prompts()) != 0 {
		t.Fatalf("Answered %d, asked %v", s.Answered(), r.prompts())
	}
	t.Setenv(EnvToken, s.token)
	if resp, ok := ask("deploy@192.0.2.10's password: ", ""); !ok || resp.Answer != "secret" {
		t.Fatalf("the password was used up by bad requests: %+v %v", resp, ok)
	}
}

func TestBadRequest(t *testing.T) {
	s := start(t, nil, func(Prompt) (string, bool, bool) {
		t.Error("a malformed request reached the handler")
		return "", false, true
	})
	c, err := net.Dial("unix", s.sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write([]byte("not json\n")); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := b.ReadFrom(c); err != nil || b.Len() != 0 {
		t.Fatalf("reply to a malformed request: %q %v", b.String(), err)
	}
}

// TestClose: Close removes the socket and wipes the passwords, also the
// ones never sent and the one the human typed.
func TestClose(t *testing.T) {
	r := &recorder{answer: "typed", ok: true, handled: true}
	s := start(t, []Cred{{User: "deploy", HostName: "192.0.2.10", Password: "secret"}}, r.ask)
	if resp, ok := ask("root@192.0.2.10's password: ", ""); !ok || resp.Answer != "typed" {
		t.Fatalf("%+v %v", resp, ok)
	}
	s.Close()
	if _, ok := ask("deploy@192.0.2.10's password: ", ""); ok {
		t.Fatal("answered after Close")
	}
	if _, err := os.Stat(s.sock); !os.IsNotExist(err) {
		t.Fatalf("socket after Close: %v", err)
	}
	if s.Typed() != "" {
		t.Fatal("Close kept the typed password")
	}
	for _, c := range s.creds {
		if c.Password != "" {
			t.Fatal("Close kept a stored password")
		}
	}
}

// TestStartCopiesCreds: the server keeps its own copy of the credentials, so
// that wiping it does not touch the caller's slice and the other way round.
func TestStartCopiesCreds(t *testing.T) {
	creds := []Cred{{User: "deploy", HostName: "192.0.2.10", Password: "secret"}}
	start(t, creds, nil)
	creds[0].Password = "changed"
	if resp, ok := ask("deploy@192.0.2.10's password: ", ""); !ok || resp.Answer != "secret" {
		t.Fatalf("%+v %v", resp, ok)
	}
}

// client runs this test binary as ssh runs sx: as SSH_ASKPASS with the
// prompt as its argument. It has no controlling terminal, so the fallback
// to /dev/tty fails at once instead of waiting for a human.
func client(t *testing.T, prompt, kind string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], prompt)
	cmd.Env = append(os.Environ(), "SSH_ASKPASS_PROMPT="+kind)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() < 0 {
		t.Fatalf("askpass client: %v", err)
	}
	return out.String(), errOut.String(), cmd.ProcessState.ExitCode()
}

func TestClientMain(t *testing.T) {
	r := &recorder{answer: "yes", ok: true, handled: true}
	start(t, []Cred{{User: "deploy", HostName: "192.0.2.10", Password: "secret"}}, r.ask)

	if out, _, code := client(t, "deploy@192.0.2.10's password: ", ""); code != 0 || out != "secret\n" {
		t.Fatalf("stored password: exit %d, output %q", code, out)
	}
	if out, _, code := client(t, "Are you sure you want to continue connecting (yes/no/[fingerprint])? ", ""); code != 0 || out != "yes\n" {
		t.Fatalf("answered prompt: exit %d, output %q", code, out)
	}
	r.set("", true, true)
	if out, _, code := client(t, "Allow use of key /k?", "confirm"); code != 0 || out != "\n" {
		t.Fatalf("confirmed: exit %d, output %q", code, out)
	}

	r.set("", false, true)
	if out, _, code := client(t, "deploy@192.0.2.10's password: ", ""); code != 1 || out != "" {
		t.Fatalf("refused: exit %d, output %q", code, out)
	}

	r.set("", true, false)
	if out, errOut, code := client(t, "deploy@192.0.2.10's password: ", ""); code != 1 || out != "" || !strings.Contains(errOut, "needs a terminal") {
		t.Fatalf("for the terminal without one: exit %d, output %q, %q", code, out, errOut)
	}
}

func TestClientMainNoServer(t *testing.T) {
	t.Setenv(EnvSock, filepath.Join(t.TempDir(), "missing"))
	t.Setenv(EnvToken, "00")
	out, errOut, code := client(t, "deploy@192.0.2.10's password: ", "")
	if code != 1 || out != "" || !strings.Contains(errOut, "needs a terminal") {
		t.Fatalf("exit %d, output %q, %q", code, out, errOut)
	}
}
