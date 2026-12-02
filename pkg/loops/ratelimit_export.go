package loops

import "time"

// DetectRateLimit reports whether a CLI's output and exit code show an exhausted
// quota, with the reset time when the CLI gives it. Used by pkg/autoloop.
func DetectRateLimit(output string, exitCode int, now time.Time) (bool, time.Time, string) {
	return detectRateLimit(output, exitCode, 0, false, now)
}
