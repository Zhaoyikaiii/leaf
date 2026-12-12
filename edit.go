package main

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

func query(a *application, ctx context.Context, req index.QueryRequest) (index.QueryResult, error) {
	return a.store.Query(ctx, a.root, req, a.vectors)
}

func packContext(a *application, ctx context.Context, req index.ContextRequest) (index.PackedContext, error) {
	return a.store.PackContext(ctx, a.root, req, a.vectors)
}
