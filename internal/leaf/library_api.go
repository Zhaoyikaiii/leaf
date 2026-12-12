package leaf

import (
	"context"

	"leaf.local/app/internal/index"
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
