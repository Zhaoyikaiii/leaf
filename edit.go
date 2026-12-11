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

func (a *application) saveNote(ctx context.Context, req index.EditRequest) (index.EditResult, error) {
	result, err := a.store.EditNote(ctx, a.root, req)
	if err == nil && result.Updated {
		a.scheduleIndex([]string{result.Path})
	}
	return result, err
}

func (a *application) edit(w http.ResponseWriter, r *http.Request) {
	var req index.EditRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20))
	dec.DisallowUnknownFields()
	err := dec.Decode(&req)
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
			apiError(w, http.StatusBadRequest, errors.New("笔记写入请求格式错误"))
		}
		return
	}
	result, err := a.saveNote(r.Context(), req)
	var conflict *index.EditConflict
	switch {
	case errors.As(err, &conflict):
		writeJSON(w, http.StatusConflict, editConflictResponse{Error: conflict.Error(), EditConflict: conflict})
	case err != nil:
		reportError(w, err)
	default:
		writeJSON(w, http.StatusOK, result)
	}
}
