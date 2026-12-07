package tools

import "strings"

const RedactedValue = "***REDACTED***"

var sensitiveArgKeySubstrings = []string{
	"pin",
	"otp",
	"password",
	"passwd",
	"secret",
	"token",
	"api_key",
	"apikey",
	"authorization",
	"cookie",
	"private_key",
	"master_key",
	"credential",
	"spoken_pin",
}

// IsSensitiveArgKey reports whether a tool argument key likely holds a secret, PIN, OTP, or credential.
func IsSensitiveArgKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	if lower == "" {
		return false
	}
	for _, sub := range sensitiveArgKeySubstrings {
		if strings.Contains(lower, sub) {
			return true
		}
	}
	return false
}

// RedactSensitiveArgs returns a deep-sanitized copy of args with secret/PIN/OTP values replaced.
func RedactSensitiveArgs(args map[string]any) map[string]any {
	if len(args) == 0 {
		return args
	}
	out := make(map[string]any, len(args))
	for k, v := range args {
		if IsSensitiveArgKey(k) {
			out[k] = RedactedValue
			continue
		}
		out[k] = redactSensitiveValue(v)
	}
	return out
}

func redactSensitiveValue(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		return RedactSensitiveArgs(tv)
	case []any:
		cp := make([]any, len(tv))
		for i, item := range tv {
			cp[i] = redactSensitiveValue(item)
		}
		return cp
	default:
		return v
	}
}
