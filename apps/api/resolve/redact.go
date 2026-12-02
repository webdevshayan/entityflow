package resolve

import "strings"

// redact masks every occurrence of the user's BYOK key in a string destined
// for logs, metrics or error bodies. It is the single choke point: nothing
// derived from a provider response or request may reach an output stream
// without passing through here.
func redact(s, secret string) string {
	if secret == "" {
		return s
	}

	return strings.ReplaceAll(s, secret, "[redacted]")
}
