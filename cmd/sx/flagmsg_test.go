package main

import (
	"errors"
	"testing"
)

func TestFlagMsg(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		want string
	}{
		{
			name: "value contains for",
			err:  errors.New(`invalid value "1 for 2: bytes" for flag -M: bad size`),
			want: `bad value "1 for 2: bytes" for -M`,
		},
		{
			name: "simple value",
			err:  errors.New(`invalid value "bad" for flag -M: bad size`),
			want: `bad value "bad" for -M`,
		},
		{
			name: "boolean value",
			err:  errors.New(`invalid boolean value "maybe" for flag -json: parse error`),
			want: `bad value "maybe" for -json`,
		},
		{
			name: "unknown option",
			err:  errors.New("flag provided but not defined: -wat"),
			want: "unknown option -wat",
		},
		{
			name: "needs argument",
			err:  errors.New("flag needs an argument: -M"),
			want: "-M needs a value",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := flagMsg(c.err); got != c.want {
				t.Fatalf("flagMsg() = %q, want %q", got, c.want)
			}
		})
	}
}
