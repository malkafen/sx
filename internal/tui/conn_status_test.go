package tui

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/malkafen/sx/internal/app"
)

func TestConnStatusBeforeLogin(t *testing.T) {
	failure := errors.New("could not start")
	warning := &app.Warning{Err: errors.New("host changed")}
	for _, tc := range []struct {
		name     string
		result   app.Result
		want     loginStatus
		failures []string
	}{
		{
			name: "error before cancellation", result: app.Result{Err: failure, Cancelled: true},
			want: loginStatus{"web: could not start", 2, true, false}, failures: []string{"web: could not start"},
		},
		{
			name: "cancelled", result: app.Result{Cancelled: true, LastLine: "stopped", Code: 255},
			want: loginStatus{"web: cancelled", 2, false, false},
		},
		{
			name: "no last line", result: app.Result{Host: "web", Code: 255},
			want: loginStatus{"web: exit 255", 2, true, false}, failures: []string{"web: exit 255"},
		},
		{
			name: "warning after failure", result: app.Result{Host: "web", LastLine: "refused", Code: 255, Err: warning},
			want: loginStatus{"web: refused; warning: host changed", 3, true, false}, failures: []string{"web: refused"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &model{batch: &batch{n: 2}}
			m.setSlip("prior")
			m.connStatus(&app.Session{Host: "web", Result: tc.result})
			checkLoginStatus(t, m, tc.want)
			if !slices.Equal(m.batch.fails, tc.failures) {
				t.Fatalf("batch failures %q, want %q", m.batch.fails, tc.failures)
			}
		})
	}
}

func TestConnStatusUnsaved(t *testing.T) {
	setup(t, "lab")
	s, err := app.Prepare(app.Request{Tenant: "lab", Target: "192.0.2.3"})
	if err != nil {
		t.Fatal(err)
	}
	s.Result = app.Result{Code: 255, LastLine: "refused"}
	m := &model{}
	m.connStatus(s)
	checkLoginStatus(t, m, loginStatus{"192.0.2.3 (not saved): refused", 1, true, false})
}

func TestConnStatusAfterLogin(t *testing.T) {
	failure := errors.New("not saved")
	warning := fmt.Errorf("save: %w", &app.Warning{Err: errors.New("host changed")})
	groups := []string{"ssh", "ops"}
	for _, tc := range []struct {
		name     string
		result   app.Result
		existing string
		want     loginStatus
	}{
		{"error after login", app.Result{Err: failure}, "", loginStatus{"not saved", 2, true, false}},
		{"error before loss", app.Result{Err: failure, Code: 255}, "", loginStatus{"not saved", 2, true, false}},
		{"lost after save", app.Result{Code: 255, Saved: true}, "", loginStatus{"prior", 1, true, true}},
		{"lost with warning", app.Result{Code: 255, Err: warning}, "", loginStatus{"save: warning: host changed", 2, true, false}},
		{"saved", app.Result{Saved: true}, "", loginStatus{"saved as web", 2, false, false}},
		{"saved before cancellation", app.Result{Saved: true, Code: 255, Cancelled: true}, "", loginStatus{"saved as web; exit 255", 2, true, false}},
		{"saved with exit", app.Result{Code: 3, Saved: true, JumpSaved: "jump"}, "", loginStatus{"saved as web, jump as jump; exit 3", 2, false, false}},
		{"cancelled after login", app.Result{Code: 255, Cancelled: true}, "", loginStatus{"web: exit 255", 2, true, false}},
		{"exit before existing", app.Result{Code: 1}, "web", loginStatus{"web: exit 1", 2, false, false}},
		{"existing before groups", app.Result{GroupsAdded: groups}, "web", loginStatus{"already saved as web", 2, false, false}},
		{"groups", app.Result{GroupsAdded: groups}, "", loginStatus{"web closed; added to groups ssh, ops", 2, false, false}},
		{"warning after close", app.Result{Err: warning}, "", loginStatus{"web closed; save: warning: host changed", 3, true, false}},
		{"closed", app.Result{}, "", loginStatus{"web closed", 2, false, false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &model{batch: &batch{n: 2}}
			m.setSlip("prior")
			s := &app.Session{Host: "web", Existing: tc.existing, Result: tc.result}
			s.Result.Host = "web"
			s.Result.Authed = true
			m.connStatus(s)
			checkLoginStatus(t, m, tc.want)
			if len(m.batch.fails) != 0 {
				t.Fatalf("unexpected batch failures %q", m.batch.fails)
			}
		})
	}
}
