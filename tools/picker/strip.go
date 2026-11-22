package main

import (
	"errors"
	"fmt"
	"strings"
)

// regexAfter are the words after which a / starts a regular expression and is
// not a division.
var regexAfter = map[string]bool{
	"return": true, "typeof": true, "case": true, "in": true, "of": true,
	"new": true, "delete": true, "void": true, "throw": true, "else": true, "do": true,
}

// stripComments removes the comments of a script, and the indentation and the
// empty lines that are left, so that it takes less room in a javascript: URL.
// It reads strings and regular expressions, so a // inside either stays, and
// it refuses what it would have to guess at: template literals, and a string
// or a regular expression that does not end on its line. The scripts of the
// picker are written to be read by it.
func stripComments(src string) (string, error) {
	var out strings.Builder
	line := 1
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '\n':
			line++
			out.WriteByte(c)
			i++
		case c == '\'' || c == '"':
			end, err := scanString(src, i)
			if err != nil {
				return "", fmt.Errorf("line %d: %w", line, err)
			}
			out.WriteString(src[i:end])
			i = end
		case c == '`':
			return "", fmt.Errorf("line %d: template literals are not supported", line)
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return "", fmt.Errorf("line %d: a comment that does not end", line)
			}
			line += strings.Count(src[i:i+2+end], "\n")
			i += 2 + end + 2
			// Two tokens that a comment kept apart stay apart.
			out.WriteByte(' ')
		case c == '/':
			if startsRegex(out.String()) {
				end, err := scanRegex(src, i)
				if err != nil {
					return "", fmt.Errorf("line %d: %w", line, err)
				}
				out.WriteString(src[i:end])
				i = end
			} else {
				out.WriteByte(c)
				i++
			}
		default:
			out.WriteByte(c)
			i++
		}
	}
	var lines []string
	for _, l := range strings.Split(out.String(), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "\n"), nil
}

// scanString returns the index after the string that starts at i.
func scanString(src string, i int) (int, error) {
	quote := src[i]
	for j := i + 1; j < len(src); j++ {
		switch src[j] {
		case '\\':
			if j+1 < len(src) && src[j+1] == '\n' {
				return 0, errors.New("a string continues on the next line")
			}
			j++
		case '\n':
			return 0, errors.New("a string that does not end")
		case quote:
			return j + 1, nil
		}
	}
	return 0, errors.New("a string that does not end")
}

// scanRegex returns the index after the regular expression that starts at i.
func scanRegex(src string, i int) (int, error) {
	inClass := false
	for j := i + 1; j < len(src); j++ {
		switch src[j] {
		case '\\':
			j++
		case '\n':
			return 0, errors.New("a regular expression that does not end")
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '/':
			if !inClass {
				return j + 1, nil
			}
		}
	}
	return 0, errors.New("a regular expression that does not end")
}

// startsRegex says whether a / after what has been written so far starts a
// regular expression: it does at the start, after an operator or a bracket
// that opens, and after a few words.
func startsRegex(written string) bool {
	t := strings.TrimRight(written, " \t\r\n")
	if t == "" {
		return true
	}
	// i++ / 2 divides; nothing is made a regular expression by a prefix ++.
	if strings.HasSuffix(t, "++") || strings.HasSuffix(t, "--") {
		return false
	}
	switch t[len(t)-1] {
	case '(', ',', '=', ':', '[', '!', '&', '|', '?', '{', '}', ';', '+', '-', '*', '%', '<', '>', '~', '^':
		return true
	}
	j := len(t)
	for j > 0 && isWordByte(t[j-1]) {
		j--
	}
	return regexAfter[t[j:]]
}

func isWordByte(b byte) bool {
	return b == '_' || b == '$' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}
