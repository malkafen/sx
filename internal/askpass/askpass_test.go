package askpass

import "testing"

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
