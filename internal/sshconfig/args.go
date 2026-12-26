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
		if quoteAll || arg == "" || strings.HasPrefix(arg, "#") || strings.ContainsAny(arg, " \t'\"\\") {
			arg = strings.ReplaceAll(arg, `\`, `\\`)
			arg = quote + strings.ReplaceAll(arg, quote, `\`+quote) + quote
		}
		parts[i] = arg
	}
	return strings.Join(parts, " ")
}

// OpenSSH starts a comment only when # begins an unquoted argument.
func configArgs(s string, comments bool) []string {
	args, _ := splitArgs(s, comments, "")
	return args
}

func splitArgs(s string, comments bool, option string) (args []string, allQuoted bool) {
	allQuoted = true
	for {
		s = strings.TrimLeft(s, " \t")
		if s == "" || comments && s[0] == '#' {
			return args, allQuoted
		}
		arg, rest, grouped := configArg(s, option)
		allQuoted = allQuoted && grouped
		args = append(args, arg)
		s = rest
	}
}

func configArg(s string, option string) (string, string, bool) {
	grouped := false
	var arg strings.Builder
	var quote byte
	for len(s) > 0 {
		c := s[0]
		s = s[1:]
		if argSeparator(c, quote) {
			break
		}
		switch {
		case c == '\\' && len(s) > 0:
			c, s = argEscape(s, quote)
			arg.WriteByte(c)
		case quote == 0 && opensQuote(c, arg.String(), option, s):
			quote = c
			grouped = true
		case quote != 0 && c == quote && closesQuote(c, option, s):
			quote = 0
		default:
			arg.WriteByte(c)
		}
	}
	return arg.String(), s, grouped
}

func opensQuote(c byte, word, option, rest string) bool {
	// In hosts.yaml, a single quote inside a word is literal except after an assignment.
	if c != '\'' {
		return c == '"'
	}
	switch option {
	case "SetEnv":
		return (word == "" || strings.IndexByte(word, '=') == len(word)-1) && hasClosingQuote(rest, option)
	case "UserKnownHostsFile", "SendEnv":
		return word == "" && hasClosingQuote(rest, option)
	}
	return true
}

func closesQuote(c byte, option, rest string) bool {
	switch option {
	case "SetEnv", "UserKnownHostsFile", "SendEnv":
		return c != '\'' || rest == "" || argSeparator(rest[0], 0)
	}
	return true
}

func hasClosingQuote(s, option string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '\'':
			if closesQuote(s[i], option, s[i+1:]) {
				return true
			}
		}
	}
	return false
}

func argSeparator(c, quote byte) bool {
	return quote == 0 && (c == ' ' || c == '\t')
}

func argEscape(s string, quote byte) (byte, string) {
	next := s[0]
	if strings.IndexByte(`\'"`, next) >= 0 || argSeparator(next, quote) {
		return next, s[1:]
	}
	return '\\', s
}
