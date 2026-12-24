package browser

import "context"

// Logger is the package's event sink. Each call takes the event name and its fields.
// The caller supplies an adapter; a nil Logger is treated as NopLogger.
type Logger interface {
	Info(event string, fields map[string]any)
	Warn(event string, fields map[string]any)
	Error(event string, fields map[string]any)
}

// NopLogger discards every event.
type NopLogger struct{}

func (NopLogger) Info(string, map[string]any)  {}
func (NopLogger) Warn(string, map[string]any)  {}
func (NopLogger) Error(string, map[string]any) {}

// safeLogger returns l, or NopLogger when l is nil (a nil
// logger is silent, and so is a nil Logger here).
func safeLogger(l Logger) Logger {
	if l == nil {
		return NopLogger{}
	}
	return l
}

// PreflightCheck is a caller-supplied pre-launch check, run by PreFlight after the
// package's own binary and profile-directory checks. A non-nil error blocks the launch.
type PreflightCheck func(ctx context.Context, h Hat) error

// Deps carries the caller-supplied ports.
type Deps struct {
	// Log receives events; nil means NopLogger.
	Log Logger
	// Preflight checks run in order after the built-in checks. The zero value runs
	// NO caller-supplied checks, so a caller that needs the client-certificate
	// check must register it; omitting it is a silent fail-open.
	Preflight []PreflightCheck
	// StatusProbes append rows to Status() output, in order, after the built-in rows.
	StatusProbes []func() []StatusItem
	// PolicyPath is the file Launch looks at for its advisory "policy installed"
	// field. Empty means ManagedPolicyPath; it exists so that tests do not read it.
	PolicyPath string
	// Notice, when set, receives one plain-language line each time Launch leaves a
	// throwaway hat's data in place because the hat looks in use (or the process
	// table could not be read). Nil means no line; the event log has it either way.
	Notice func(msg string)
}
