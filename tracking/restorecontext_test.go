package tracking

import (
	"context"
	"testing"
)

func TestRestoreContext_MarksAreSeenByTheProviderAndDefaultToNone(t *testing.T) {
	plain := context.Background()

	if IsRestore(plain) || IsBackgroundRestore(plain) {
		t.Fatal("an unmarked context is not a restore")
	}

	foreground := WithRestore(plain)

	if !IsRestore(foreground) || IsBackgroundRestore(foreground) {
		t.Fatal("WithRestore should mark a foreground restore")
	}

	background := WithBackgroundRestore(plain)

	if !IsRestore(background) || !IsBackgroundRestore(background) {
		t.Fatal("WithBackgroundRestore should mark a background restore, which is also a restore")
	}

	// A timeout derived from a marked context keeps the mark.
	derived, cancel := context.WithCancel(foreground)
	defer cancel()

	if !IsRestore(derived) {
		t.Fatal("the mark must survive deriving a context")
	}
}
