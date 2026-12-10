// Package testutil supplies failure injection for vault transaction tests.
package testutil

import (
	"context"
	"errors"

	"theforest/cli/ent"
	"theforest/cli/ent/hook"
	"theforest/cli/ent/note"
)

// RejectIndexPath makes Ent fail while saving a specific note inside a sync transaction.
func RejectIndexPath(client *ent.Client, rel string) {
	client.Note.Use(hook.If(hook.FixedError(errors.New("injected index write failure")), func(_ context.Context, m ent.Mutation) bool {
		path, _ := m.Field(note.FieldRelPath)
		return path == rel
	}))
}
