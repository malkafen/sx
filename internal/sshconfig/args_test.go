package sshconfig

import (
	"math/rand"
	"slices"
	"testing"
)

func TestSplitKV(t *testing.T) {
	testHome(t)
	for _, tc := range []struct{ line, key, value string }{
		{"", "", ""},
		{"Host", "Host", ""},
		{"Port=", "Port", ""},
		{"Host\t web mirror  ", "Host", "web mirror"},
		{"User=deploy", "User", "deploy"},
		{"Port \t= \t2222\t", "Port", "2222"},
		{"SetEnv=A=1 B=2", "SetEnv", "A=1 B=2"},
		{"SetEnv ==x", "SetEnv", "=x"},
		{`Include "my file" # local`, "Include", `"my file" # local`},
	} {
		k, v := splitKV(tc.line)
		if k != tc.key || v != tc.value {
			t.Errorf("splitKV(%q) = %q, %q, want %q, %q", tc.line, k, v, tc.key, tc.value)
		}
	}
}

func TestConfigArgs(t *testing.T) {
	testHome(t)
	for _, tc := range []struct {
		line          string
		args, comment []string
	}{
		{" \t ", nil, nil},
		{"# only", nil, []string{"#", "only"}},
		{"a#b\t c  # tail", []string{"a#b", "c"}, []string{"#", "tail"}},
		{`'#first' "#two words" #end`, []string{"#first", "#two words"}, []string{"#end"}},
		{`one" and "'two' "" '' x=""`, []string{"one and two", "", "", "x="}, nil},
		{`'one "two"' "three 'four'"`, []string{`one "two"`, "three 'four'"}, nil},
		{`a\ b c\'d \"e\" f\\g \x \#`, []string{"a b", "c'd", `"e"`, `f\g`, `\x`, `\#`}, nil},
		{"a\\\tb\t'c\td'", []string{"a\tb", "c\td"}, nil},
		{`"a\ b" 'c\'d' "e\"f"`, []string{`a\ b`, "c'd", `e"f`}, nil},
		{`a 'b # c`, []string{"a", "b # c"}, nil},
		{`"open ended`, []string{"open ended"}, nil},
		{`last\`, []string{`last\`}, nil},
	} {
		for _, comments := range []bool{true, false} {
			want := tc.args
			if !comments {
				want = slices.Concat(tc.args, tc.comment)
			}
			if got := configArgs(tc.line, comments); !slices.Equal(got, want) {
				t.Errorf("configArgs(%q, %t) = %q, want %q", tc.line, comments, got, want)
			}
		}
	}
}

func TestJoinArgs(t *testing.T) {
	testHome(t)
	for _, tc := range []struct {
		args           []string
		all            bool
		single, double string
	}{
		{nil, false, "", ""},
		{[]string{"", "a", "a#b", "#c"}, false, `'' a a#b '#c'`, `"" a a#b "#c"`},
		{[]string{"one two", "a\tb"}, false, "'one two' 'a\tb'", "\"one two\" \"a\tb\""},
		{[]string{`a'b`, `a "b"`, `end\`}, false, `'a\'b' 'a "b"' 'end\\'`, `"a'b" "a \"b\"" "end\\"`},
		{[]string{"one", "two words", ""}, true, `'one' 'two words' ''`, `"one" "two words" ""`},
		{[]string{`a"b`}, false, `'a"b'`, `"a\"b"`},
		{[]string{`a"b`, `a'b`}, true, `'a"b' 'a\'b'`, `"a\"b" "a'b"`},
	} {
		for _, q := range []struct{ quote, want string }{{"'", tc.single}, {`"`, tc.double}} {
			got := joinArgs(tc.args, q.quote, tc.all)
			if got != q.want {
				t.Errorf("joinArgs(%q, %q, %t) = %q, want %q", tc.args, q.quote, tc.all, got, q.want)
			}
			checkRoundTrip(t, tc.args, got)
		}
	}
}

func checkRoundTrip(t *testing.T, args []string, line string) {
	t.Helper()
	for _, comments := range []bool{true, false} {
		if got := configArgs(line, comments); !slices.Equal(got, args) {
			t.Fatalf("round trip %q via %q (comments %t) = %q", args, line, comments, got)
		}
	}
}

func TestArgsRoundTrip(t *testing.T) {
	testHome(t)
	rng := rand.New(rand.NewSource(42))
	for _, all := range []bool{false, true} {
		const alphabet = "ab09= #\t\"'\\"
		for range 500 {
			args := make([]string, 1+rng.Intn(6))
			for i := range args {
				b := make([]byte, rng.Intn(16))
				for j := range b {
					b[j] = alphabet[rng.Intn(len(alphabet))]
				}
				args[i] = string(b)
			}
			for _, quote := range []string{"'", `"`} {
				checkRoundTrip(t, args, joinArgs(args, quote, all))
			}
		}
	}
}
