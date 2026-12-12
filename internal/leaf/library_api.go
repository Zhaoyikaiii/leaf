package leaf

import (
	"context"
	"errors"

	"leaf.local/app/internal/index"
	"leaf.local/app/internal/semantic"
)

// Library exposes only the operations available to the desktop renderer.
// Folder selection and shutdown stay with the native host.
type Library struct {
	host   libraryHost
	cancel context.CancelFunc
}

func NewLibrary(ctx context.Context, data, model string) *Library {
	ctx, cancel := context.WithCancel(ctx)
	return &Library{host: libraryHost{ctx: ctx, data: data, modelDir: model}, cancel: cancel}
}

func OpenFolder(l *Library, root string) (string, error) {
	return l.host.open(root)
}

// ConfigureModel is called only after native folder selection. Desktop
// indexing never runs automatic inference, so all vector users are pinned
// by libraryCall while we swap services.
func ConfigureModel(l *Library, dir string) {
	h := &l.host
	h.switchMu.Lock()
	defer h.switchMu.Unlock()
	h.modelDir = dir
	if h.current == nil {
		return
	}
	reader, writer := h.current.store.Databases()
	next := semantic.New(reader, writer, dir)
	h.mu.Lock()
	old := h.current.vectors
	h.current.vectors = next
	h.mu.Unlock()
	old.Close()
}

func CloseLibrary(l *Library) {
	l.cancel()
	l.host.close()
}

// Pin the active store until the operation ends. Either page navigation
// or desktop shutdown can cancel a call waiting on SQLite or inference.
func libraryCall[T any](l *Library, ctx context.Context, run func(*application, context.Context) (T, error)) (T, error) {
	h := &l.host
	h.mu.RLock()
	defer h.mu.RUnlock()
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if err := h.ctx.Err(); err != nil {
		return zero, err
	}
	if h.current == nil {
		return zero, errNoLibrary
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(h.ctx, cancel)
	defer stop()
	return run(h.current, ctx)
}

func (l *Library) Status(ctx context.Context) (any, error) {
	status, err := libraryCall(l, ctx, (*application).status)
	if err == errNoLibrary {
		return emptyStatus(), nil
	}
	return status, err
}

func (l *Library) Graph(ctx context.Context) (any, error) {
	graph, err := libraryCall(l, ctx, func(a *application, ctx context.Context) (index.Graph, error) {
		return a.store.Graph(ctx)
	})
	if err == errNoLibrary {
		return emptyGraph(), nil
	}
	return graph, err
}

func (l *Library) Note(ctx context.Context, path string) (any, error) {
	return libraryCall(l, ctx, func(a *application, ctx context.Context) (any, error) {
		return a.note(ctx, path)
	})
}

func (l *Library) Query(ctx context.Context, req index.QueryRequest) (index.QueryResult, error) {
	return libraryCall(l, ctx, func(a *application, ctx context.Context) (index.QueryResult, error) {
		return query(a, ctx, req)
	})
}

func (l *Library) Reindex(ctx context.Context) error {
	_, err := libraryCall(l, ctx, func(a *application, _ context.Context) (struct{}, error) {
		a.startIndex()
		return struct{}{}, nil
	})
	return err
}

func (l *Library) Vectors(ctx context.Context) error {
	_, err := libraryCall(l, ctx, func(a *application, ctx context.Context) (struct{}, error) {
		return struct{}{}, a.startVectors(ctx)
	})
	return err
}

// The renderer supplies the root it observed. It is only a precondition,
// never a way to open a directory or redirect an in-flight write.
func workspaceCall[T any](l *Library, ctx context.Context, root string, run func(*application, context.Context) (T, error)) (T, error) {
	return libraryCall(l, ctx, func(a *application, ctx context.Context) (T, error) {
		if a.root != root {
			var zero T
			return zero, errors.New("当前笔记库已切换，请重新打开笔记")
		}
		return run(a, ctx)
	})
}

func desktopWrite[Req, Res any](l *Library, ctx context.Context, root string, req Req, run func(*index.Store, context.Context, string, Req) (Res, error), paths ...string) (Res, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) (Res, error) {
		result, err := run(a.store, ctx, a.root, req)
		if err == nil {
			a.indexCanvas(ctx, paths)
		}
		return result, err
	})
}

func (a *application) indexCanvas(ctx context.Context, paths []string) {
	a.scheduleIndex(paths)
	a.mu.RLock()
	done := a.indexDone
	a.mu.RUnlock()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (l *Library) CreateCanvasNote(ctx context.Context, root string, req index.CanvasNoteRequest) (index.EditResult, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) (index.EditResult, error) {
		return createCanvasNote(a, ctx, req)
	})
}

type SaveResult struct {
	ContentHash string              `json:"content_hash"`
	Conflict    *index.EditConflict `json:"conflict,omitempty"`
}

func (l *Library) EditNote(ctx context.Context, root string, req index.EditRequest) (SaveResult, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) (SaveResult, error) {
		return canvasEdit(a, ctx, req)
	})
}
func (l *Library) CreateNote(ctx context.Context, root string, req index.CreateRequest) (index.EditResult, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) (index.EditResult, error) {
		return canvasCreate(a, ctx, req)
	})
}
func (l *Library) ArchiveNote(ctx context.Context, root string, req index.ArchiveRequest) (index.ArchiveResult, error) {
	return desktopWrite(l, ctx, root, req, (*index.Store).ArchiveNote, req.Path, req.Destination)
}
func (l *Library) MoveNote(ctx context.Context, root string, req index.ArchiveRequest) (index.ArchiveResult, error) {
	return desktopWrite(l, ctx, root, req, (*index.Store).MoveNote)
}
func (l *Library) RenameNote(ctx context.Context, root string, req index.ArchiveRequest) (index.ArchiveResult, error) {
	return desktopWrite(l, ctx, root, req, (*index.Store).RenameNote)
}
func (l *Library) RenameFolder(ctx context.Context, root, from, to string) (index.ArchiveResult, error) {
	return desktopWrite(l, ctx, root, from, func(s *index.Store, ctx context.Context, root, from string) (index.ArchiveResult, error) {
		return s.RenameFolder(ctx, root, from, to)
	})
}
func (l *Library) TrashNote(ctx context.Context, root, path, hash string) (index.ArchiveResult, error) {
	return desktopWrite(l, ctx, root, path, func(s *index.Store, ctx context.Context, root, p string) (index.ArchiveResult, error) {
		return s.TrashNote(ctx, root, p, hash)
	}, path)
}
func (l *Library) CreateFolder(ctx context.Context, root, path string) error {
	_, err := workspaceCall(l, ctx, root, func(a *application, _ context.Context) (struct{}, error) {
		return struct{}{}, index.CreateFolder(a.root, path)
	})
	return err
}
func (l *Library) LintVault(ctx context.Context, root string, req index.LintRequest) ([]index.LintIssue, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) ([]index.LintIssue, error) {
		return canvasLint(a, ctx, req)
	})
}
func (l *Library) Workspace(ctx context.Context, root string) (index.Workspace, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) (index.Workspace, error) {
		return a.store.Workspace(ctx, a.root)
	})
}
func (l *Library) ViewPaths(ctx context.Context, root string, view index.ViewRequest) ([]string, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) ([]string, error) {
		return canvasViewPaths(a, ctx, view)
	})
}
func (l *Library) InspectSchema(ctx context.Context, root string) (index.SchemaOverview, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) (index.SchemaOverview, error) {
		return a.store.InspectSchema(ctx, a.root)
	})
}
func (l *Library) ExplainNote(ctx context.Context, root, path string) (index.NoteSchemaExplanation, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) (index.NoteSchemaExplanation, error) {
		return a.store.ExplainNote(ctx, a.root, path)
	})
}
func (l *Library) SaveAsset(ctx context.Context, root, folder, name, data string) (string, error) {
	return workspaceCall(l, ctx, root, func(a *application, _ context.Context) (string, error) {
		return index.SaveAsset(a.root, folder, name, data)
	})
}
func (l *Library) ReadAsset(ctx context.Context, root, origin, target string, wiki bool) (string, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) (string, error) {
		return index.ReadAsset(ctx, a.root, origin, target, wiki)
	})
}
func (l *Library) Replace(ctx context.Context, root, find, replacement, token string) (index.ReplaceResult, error) {
	run := func(s *index.Store, ctx context.Context, root, token string) (index.ReplaceResult, error) {
		return s.Replace(ctx, root, find, replacement, token)
	}
	if token == "" {
		return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) (index.ReplaceResult, error) {
			return run(a.store, ctx, a.root, token)
		})
	}
	return desktopWrite(l, ctx, root, token, run)
}
