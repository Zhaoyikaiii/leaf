package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"leaf.local/app/internal/index"
)

type editConflictResponse struct {
	Error string `json:"error"`
	*index.EditConflict
}

type hashConflictResponse struct {
	Error string `json:"error"`
	*index.HashConflict
}

type lintResult struct {
	Issues []index.LintIssue `json:"issues"`
}

func noteConflict(err error) (any, bool) {
	var full *index.EditConflict
	if errors.As(err, &full) {
		return editConflictResponse{Error: full.Error(), EditConflict: full}, true
	}
	var hash *index.HashConflict
	if errors.As(err, &hash) {
		return hashConflictResponse{Error: hash.Error(), HashConflict: hash}, true
	}
	return nil, false
}

func (a *application) saveNote(ctx context.Context, req index.EditRequest) (index.EditResult, error) {
	result, err := a.store.EditNote(ctx, a.root, req)
	if err == nil && result.Updated {
		a.scheduleIndex([]string{result.Path})
	}
	return result, err
}

func (a *application) createNote(ctx context.Context, req index.CreateRequest) (index.EditResult, error) {
	result, err := a.store.CreateNote(ctx, a.root, req)
	if err == nil {
		a.scheduleIndex([]string{result.Path})
	}
	return result, err
}

func (a *application) scaffoldNote(ctx context.Context, req index.ScaffoldRequest) (index.EditResult, error) {
	result, err := a.store.Scaffold(ctx, a.root, req)
	if err == nil {
		a.scheduleIndex([]string{result.Path})
	}
	return result, err
}

func (a *application) archiveNote(ctx context.Context, req index.ArchiveRequest) (index.ArchiveResult, error) {
	result, err := a.store.ArchiveNote(ctx, a.root, req)
	if result.Path != "" {
		a.scheduleIndex([]string{result.SourcePath, result.Path})
	}
	return result, err
}

func decodeRequest(w http.ResponseWriter, r *http.Request, dest any, maxBytes int64, message string) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	dec.DisallowUnknownFields()
	err := dec.Decode(dest)
	if err == nil {
		switch err = dec.Decode(&struct{}{}); err {
		case io.EOF:
			err = nil
		case nil:
			err = errors.New("multiple JSON values")
		}
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			apiError(w, http.StatusRequestEntityTooLarge, tooLarge)
		} else {
			apiError(w, http.StatusBadRequest, errors.New(message))
		}
		return false
	}
	return true
}

func noteMutation[Req, Res any](write func(*application, context.Context, Req) (Res, error), status int) func(*application, http.ResponseWriter, *http.Request) {
	return func(a *application, w http.ResponseWriter, r *http.Request) {
		var req Req
		if !decodeRequest(w, r, &req, 16<<20, "笔记写入请求格式错误") {
			return
		}
		result, err := write(a, r.Context(), req)
		var lintErr *index.LintError
		if conflict, ok := noteConflict(err); ok {
			writeJSON(w, http.StatusConflict, conflict)
		} else if errors.As(err, &lintErr) {
			writeJSON(w, http.StatusUnprocessableEntity, lintResult{Issues: lintErr.Issues})
		} else if err != nil {
			reportError(w, err)
		} else {
			writeJSON(w, status, result)
		}
	}
}
