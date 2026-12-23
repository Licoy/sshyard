package policy

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strings"
)

// Redact masks secrets in text that may be written to the audit log or
// sent to a model. It is a best-effort scan, not a parser.
//
// It masks PEM private-key blocks, bearer tokens, AWS access key ids
// (AKIA plus 16 letters or digits), GitHub tokens (ghp_, gho_, ghu_,
// ghs_, ghr_, github_pat_), sk- keys of 20 or more characters,
// api_key/access_token/password/passwd/token/secret assignments (equals
// or colon, including --password=), mysql/mariadb -p passwords, and
// user:password in URLs. An attached mysql -p value that is only letters
// (the shape of a short flag such as -print) is left alone unless the
// text names mysql or mariadb.
func Redact(s string) string { return redact(s, false) }

// RedactLines masks the same secrets while preserving line offsets for file slices
func RedactLines(s string) string { return redact(s, true) }

// RedactJSON masks the same secrets in the string values of a JSON document
// and keeps it valid JSON, which Redact on its text does not: a pattern may
// run on through a closing quote or brace. Any value named like a secret is
// masked whole. A document with nothing to mask comes back as it was; text
// that is not JSON is masked as plain text.
func RedactJSON(s string) string {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return Redact(s)
	}
	if _, err := dec.Token(); err != io.EOF {
		return Redact(s)
	}
	v, changed := redactValue(v)
	if !changed {
		return s
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return Redact(s)
	}
	return strings.TrimSuffix(out.String(), "\n")
}

// redactValue masks a decoded JSON value and reports whether it changed.
func redactValue(v any) (any, bool) {
	changed := false
	switch t := v.(type) {
	case string:
		r := Redact(t)
		return r, r != t
	case []any:
		for i := range t {
			r, c := redactValue(t[i])
			t[i], changed = r, changed || c
		}
	case map[string]any:
		for k := range t {
			if t[k] != nil && assignRE.MatchString(k+"=x") {
				t[k], changed = "[REDACTED]", true
				continue
			}
			r, c := redactValue(t[k])
			t[k], changed = r, changed || c
		}
	}
	return v, changed
}

func redact(s string, keepLines bool) string {
	if s == "" {
		return s
	}
	s = pemRE.ReplaceAllStringFunc(s, func(m string) string { return preserveRedactedLines(m, "[REDACTED-PRIVATE-KEY]", keepLines) })
	s = urlRE.ReplaceAllString(s, "${1}${2}:[REDACTED]@")
	s = bearerRE.ReplaceAllString(s, "Bearer [REDACTED]")
	s = awsRE.ReplaceAllString(s, "[REDACTED-AWS-KEY]")
	s = ghTokenRE.ReplaceAllString(s, "[REDACTED]")
	s = ghPatRE.ReplaceAllString(s, "[REDACTED]")
	s = skTokenRE.ReplaceAllString(s, "[REDACTED]")
	s = assignRE.ReplaceAllStringFunc(s, func(m string) string {
		parts := assignRE.FindStringSubmatch(m)
		value := "[REDACTED]"
		if parts[4][0] == '"' || parts[4][0] == '\'' {
			value = parts[4][:1] + value + parts[4][:1]
		}
		return preserveRedactedLines(m, parts[1]+parts[2]+parts[3]+value, keepLines)
	})
	s = longFlagRE.ReplaceAllString(s, "${1} [REDACTED]")
	s = redactMySQLPassword(s)
	return s
}

var (
	pemRE      = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	urlRE      = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)([^/\s:@]+):([^@\s/]+)@`)
	bearerRE   = regexp.MustCompile(`(?i)Bearer[ \t]+[A-Za-z0-9._~+/=-]+`)
	awsRE      = regexp.MustCompile(`AKIA[A-Z0-9]{16}`)
	ghTokenRE  = regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,}\b`)
	ghPatRE    = regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}\b`)
	skTokenRE  = regexp.MustCompile(`\bsk-[A-Za-z0-9]{20,}\b`)
	assignRE   = regexp.MustCompile(`(?i)(["']?)\b((?:[a-z0-9]+[_-])*(?:api[_-]?key|access[_-]?token|secret[_-]?access[_-]?key|private[_-]?key|client[_-]?secret|password|passwd|token|secret))(["']?[ \t]*[:=][ \t]*)("(?:\\.|[^"\\])*"|'[^']*'|[^\s,;}]+)`)
	longFlagRE = regexp.MustCompile(`(?i)(--(?:password|passwd|token|secret))[ \t]+\S+`)
	mysqlRE    = regexp.MustCompile(`(?i)(^|[\s])(-p)(\S+)`)
	mysqlSpRE  = regexp.MustCompile(`(?i)(^|[\s])(-p)[ \t]+(\S+)`)
	sqlWord    = regexp.MustCompile(`(?i)\b(?:mysql|mariadb)\b`)
)

func redactMySQLPassword(s string) string {
	sql := sqlWord.MatchString(s)
	if sql {
		s = mysqlSpRE.ReplaceAllString(s, "${1}${2} [REDACTED]")
	}
	return mysqlRE.ReplaceAllStringFunc(s, func(m string) string {
		parts := mysqlRE.FindStringSubmatch(m)
		if len(parts) != 4 {
			return m
		}
		lead, flag, val := parts[1], parts[2], parts[3]
		if val == "" {
			return m
		}
		letters := true
		for _, r := range val {
			if r < 'A' || (r > 'Z' && r < 'a') || r > 'z' {
				letters = false
				break
			}
		}
		if letters && !sql {
			return m
		}
		return lead + flag + "[REDACTED]"
	})
}

func preserveRedactedLines(raw, replacement string, keep bool) string {
	if keep {
		replacement += strings.Repeat("\n", strings.Count(raw, "\n")-strings.Count(replacement, "\n"))
	}
	return replacement
}
