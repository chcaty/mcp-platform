package lifecycle

import "errors"

// ErrNotCancelable means execution has passed the operation's cancellation
// boundary. The caller must reread the record before choosing its next action.
var ErrNotCancelable = errors.New("task cannot be canceled in its current phase")
