package leaf

import (
	"context"
	"errors"
	"net/http"

	"leaf.local/app/internal/index"
)

type lintResult struct {
	Issues []index.LintIssue `json:"issues"`
}

// HTTP and MCP expose the same structured conflicts and lint diagnostics.
func noteProblem(err error) (int, any) {
	if full, ok := errors.AsType[*index.EditConflict](err); ok {
		return http.StatusConflict, struct {
			Error string `json:"error"`
			*index.EditConflict
		}{full.Error(), full}
	}
	if hash, ok := errors.AsType[*index.HashConflict](err); ok {
		return http.StatusConflict, struct {
			Error string `json:"error"`
			*index.HashConflict
		}{hash.Error(), hash}
	}
	if lint, ok := errors.AsType[*index.LintError](err); ok {
		return http.StatusUnprocessableEntity, lintResult{lint.Issues}
	}
	return 0, nil
}

type operation[Req, Res any] func(*application, context.Context, Req) (Res, error)

func writeNote[Req any](write func(*index.Store, context.Context, string, Req) (index.EditResult, error)) operation[Req, index.EditResult] {
	return func(a *application, ctx context.Context, req Req) (index.EditResult, error) {
		result, err := write(a.store, ctx, a.root, req)
		if err == nil && result.Updated {
			a.scheduleIndex([]string{result.Path})
		}
		return result, err
	}
}

func archiveNote(a *application, ctx context.Context, req index.ArchiveRequest) (index.ArchiveResult, error) {
	result, err := a.store.ArchiveNote(ctx, a.root, req)
	if result.Path != "" {
		a.scheduleIndex([]string{result.SourcePath, result.Path})
	}
	return result, err
}

func moveNote(a *application, ctx context.Context, req index.ArchiveRequest) (index.ArchiveResult, error) {
	result, err := a.store.MoveNote(ctx, a.root, req)
	if err == nil && result.Path != "" {
		a.scheduleIndex(nil)
	}
	return result, err
}

func query(a *application, ctx context.Context, req index.QueryRequest) (index.QueryResult, error) {
	return a.store.Query(ctx, a.root, req, a.vectors)
}

func packContext(a *application, ctx context.Context, req index.ContextRequest) (index.PackedContext, error) {
	return a.store.PackContext(ctx, a.root, req, a.vectors)
}

type canvasRequest[T any] struct {
	Root string `json:"root"`
	Note T      `json:"note"`
}

func canvasOperation[Req, Res any](run operation[Req, Res]) operation[canvasRequest[Req], Res] {
	return func(a *application, ctx context.Context, req canvasRequest[Req]) (Res, error) {
		if req.Root != a.root {
			var zero Res
			return zero, index.ErrInvalidEdit
		}
		return run(a, ctx, req.Note)
	}
}

func canvasEdit(a *application, ctx context.Context, req index.EditRequest) (SaveResult, error) {
	result, err := a.store.EditNote(ctx, a.root, req)
	if conflict, ok := errors.AsType[*index.EditConflict](err); ok {
		return SaveResult{Conflict: conflict}, nil
	}
	if err == nil && result.Updated {
		a.indexCanvas(ctx, []string{result.Path})
	}
	return SaveResult{ContentHash: result.ContentHash}, err
}

func canvasCreate(a *application, ctx context.Context, req index.CreateRequest) (index.EditResult, error) {
	result, err := a.store.CreateNote(ctx, a.root, req)
	if err == nil {
		a.indexCanvas(ctx, []string{result.Path})
	}
	return result, err
}

func createCanvasNote(a *application, ctx context.Context, req index.CanvasNoteRequest) (index.EditResult, error) {
	result, err := a.store.CreateCanvasNote(ctx, a.root, req)
	if err == nil {
		paths := []string{result.Path}
		if req.Source != "" && !req.Reverse {
			paths = append(paths, req.Source)
		}
		a.indexCanvas(ctx, paths)
	}
	return result, err
}

func canvasWorkspace(a *application, ctx context.Context, _ struct{}) (index.Workspace, error) {
	return a.store.Workspace(ctx, a.root)
}

func canvasViewPaths(a *application, ctx context.Context, req index.ViewRequest) ([]string, error) {
	return a.store.ViewPaths(ctx, a.root, req)
}

func canvasInspectSchema(a *application, ctx context.Context, _ struct{}) (index.SchemaOverview, error) {
	return a.store.InspectSchema(ctx, a.root)
}

type explainRequest struct {
	Path string `json:"path"`
}

func canvasExplainNote(a *application, ctx context.Context, req explainRequest) (index.NoteSchemaExplanation, error) {
	return a.store.ExplainNote(ctx, a.root, req.Path)
}

func canvasLint(a *application, ctx context.Context, req index.LintRequest) ([]index.LintIssue, error) {
	issues, err := index.LintVault(ctx, a.root, req)
	if issues == nil {
		issues = []index.LintIssue{}
	}
	return issues, err
}

type assetUpload struct {
	Folder string `json:"folder"`
	Name   string `json:"name"`
	Data   string `json:"data"`
}

func canvasUpload(a *application, _ context.Context, req assetUpload) (string, error) {
	return index.SaveAsset(a.root, req.Folder, req.Name, req.Data)
}

type assetRead struct {
	Origin string `json:"origin"`
	Target string `json:"target"`
	Wiki   bool   `json:"wiki"`
}

func canvasAsset(a *application, ctx context.Context, req assetRead) (string, error) {
	return index.ReadAsset(ctx, a.root, req.Origin, req.Target, req.Wiki)
}
