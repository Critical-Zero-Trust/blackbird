package hatsedit

import (
	"errors"
	"fmt"
	"strings"
)

// Two values the platform files share. They are tested with errors.Is and never shown:
// errSwapUnsupported (this system or file system has no atomic exchange of two files) makes
// the editor fall back to a plain rename; errCloneUnavailable (no copy-on-write clone)
// makes it copy the file.
var (
	errSwapUnsupported  = errors.New("atomic swap not supported")
	errCloneUnavailable = errors.New("clone not available")
)

// The kinds of refusal a caller can tell apart with errors.Is.
var (
	// ErrStale: the file changed since the revision the caller last saw.
	ErrStale = errors.New("the configuration changed since it was read")
	// ErrUnsafe: the file is in a form that cannot be edited without risk (flow
	// style, anchors, aliases, tabs, a multi-line value at the changed place). The
	// *Error carries the line numbers; the user edits those lines by hand.
	ErrUnsafe = errors.New("the configuration is in a form that cannot be edited safely")
	// ErrInvalid: a value the caller gave, or the configuration that would result, is
	// not valid.
	ErrInvalid = errors.New("invalid value")
	// ErrUnknownHat: the named hat is not in the configuration.
	ErrUnknownHat = errors.New("unknown hat")
	// ErrLocked: another editor holds the lock and did not let go in time.
	ErrLocked = errors.New("the configuration is being edited by another process")
	// ErrExists: a hat of that name is already in the configuration.
	ErrExists = errors.New("a hat of that name already exists")
	// ErrConflict: the profile folder of that name already exists in the profiles
	// root and is not usable by a hat of the requested class.
	ErrConflict = errors.New("a profile folder of that name conflicts")
	// ErrNotLoadable: the file as it stands does not load or does not validate, so
	// nothing is changed in it.
	ErrNotLoadable = errors.New("the configuration does not load")
	// ErrMismatch: the edit would not have produced exactly the intended
	// configuration; nothing was written. This is a guard, not an expected outcome.
	ErrMismatch = errors.New("the edit would not produce the intended configuration")
)

// Error is a refusal. Kind is one of the Err values above (errors.Is works through
// it); Lines holds the 1-based line numbers to edit by hand, when there are any.
type Error struct {
	Kind  error
	Msg   string
	Lines []int
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString(e.Kind.Error())
	if e.Msg != "" {
		b.WriteString(": ")
		b.WriteString(e.Msg)
	}
	if len(e.Lines) > 0 {
		b.WriteString(" (")
		if len(e.Lines) == 1 {
			fmt.Fprintf(&b, "line %d", e.Lines[0])
		} else {
			b.WriteString("lines ")
			for i, l := range e.Lines {
				if i > 0 {
					b.WriteString(", ")
				}
				if i == 8 {
					b.WriteString("...")
					break
				}
				fmt.Fprintf(&b, "%d", l)
			}
		}
		b.WriteString("); edit the file by hand")
	}
	return b.String()
}

func (e *Error) Unwrap() error { return e.Kind }

func errf(kind error, format string, a ...any) *Error {
	return &Error{Kind: kind, Msg: fmt.Sprintf(format, a...)}
}

func unsafeAt(msg string, lines ...int) *Error {
	return &Error{Kind: ErrUnsafe, Msg: msg, Lines: lines}
}
