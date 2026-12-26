package sshconfig

import "strings"

func splitKV(line string) (string, string) {
	i := strings.IndexAny(line, " \t=")
	if i < 0 {
		return line, ""
	}
	k := line[:i]
	v := strings.TrimLeft(line[i:], " \t")
	v = strings.TrimPrefix(v, "=")
	return k, strings.TrimSpace(v)
}

// hosts.yaml disallows double quotes in option values, so imports use
// single quotes to preserve argument boundaries.
func joinArgs(args []string, quote string, quoteAll bool) string {
	parts := make([]string, len(args))
	for i, arg := range args {
		if quoteAll || arg == "" || strings.HasPrefix(arg, "#") || strings.ContainsAny(arg, " \t'\\") {
			arg = strings.ReplaceAll(arg, `\`, `\\`)
			arg = quote + strings.ReplaceAll(arg, quote, `\`+quote) + quote
		}
		parts[i] = arg
	}
	return strings.Join(parts, " ")
}

// OpenSSH starts a comment only when # begins an unquoted argument.
func configArgs(s string, comments bool) []string {
	var args []string
	for {
		s = strings.TrimLeft(s, " \t")
		if s == "" || comments && s[0] == '#' {
			return args
		}
		var arg strings.Builder
		var quote byte
		for len(s) > 0 {
			c := s[0]
			s = s[1:]
			if quote == 0 && (c == ' ' || c == '\t') {
				break
			}
			switch {
			case c == '\\' && len(s) > 0:
				next := s[0]
				if strings.IndexByte(`\'"`, next) >= 0 || quote == 0 && (next == ' ' || next == '\t') {
					c = next
					s = s[1:]
				}
				arg.WriteByte(c)
			case quote == 0 && (c == '\'' || c == '"'):
				quote = c
			case quote != 0 && c == quote:
				quote = 0
			default:
				arg.WriteByte(c)
			}
		}
		args = append(args, arg.String())
	}
}
