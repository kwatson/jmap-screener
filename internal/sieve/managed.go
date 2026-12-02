// SPDX-License-Identifier: Apache-2.0

package sieve

import (
	"regexp"
	"strings"
)

var (
	quotedStringRE = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
	fileRedirectRE = regexp.MustCompile(`\b(fileinto|redirect|discard|reject|ereject)\b`)
	stopRE         = regexp.MustCompile(`\bstop\s*;`)
)

// MissingStopRules inspects the content of Stalwart's "managed" script and returns
// the names of rule sections that file, redirect, discard or reject mail but never stop. Such rules
// let matching mail fall through to the screener routes and may be filed twice.
// The sender-list and vacation sections are ignored.
func MissingStopRules(content string) []string {
	var names []string
	var curName string
	var cur []string
	inRule := false

	flush := func() {
		if !inRule {
			return
		}
		body := quotedStringRE.ReplaceAllString(strings.Join(cur, "\n"), `""`)
		if fileRedirectRE.MatchString(body) && !stopRE.MatchString(body) {
			names = append(names, curName)
		}
	}

	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if value, ok := ruleMarker(trimmed); ok {
			flush()
			cur = cur[:0]
			fields := strings.SplitN(value, " ", 5)
			switch {
			case len(fields) >= 2 && (fields[1] == "senders" || fields[1] == "vacation"):
				inRule = false
			default:
				inRule = true
				curName = value
				if len(fields) == 5 {
					curName = strings.TrimSpace(fields[4])
				}
			}
			continue
		}
		cur = append(cur, line)
	}
	flush()
	return names
}

// ruleMarker matches `set "rule" "<value>";` and returns the value.
func ruleMarker(line string) (string, bool) {
	const prefix = `set "rule" "`
	if !strings.HasPrefix(line, prefix) {
		return "", false
	}
	rest := line[len(prefix):]
	end := strings.LastIndex(rest, `"`)
	if end < 0 {
		return "", false
	}
	return rest[:end], true
}
