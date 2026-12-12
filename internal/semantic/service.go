// Package semantic builds an optional, offline content-addressed index of
// note chunks. Only an explicit Start call schedules background inference.
package semantic

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"math"
	"sync"

	"leaf.local/app/internal/cache"
	"leaf.local/app/internal/dbsql"
	"leaf.local/app/internal/index"
)

var (
	ErrUnavailable = index.ErrVectorsUnavailable
	ErrNotReady    = index.ErrVectorsNotReady
)

type Status struct {
	Enabled bool   `json:"enabled"`
	Indexed int    `json:"indexed"`
	Total   int    `json:"total"`
	Busy    bool   `json:"busy"`
	Error   string `json:"error,omitempty"`
}
type Hit = index.Hit

type Service struct {
	reader       *sql.DB
	writer       *sql.DB
	model        *localModel
	embeddings   cache.Recent[string, []float32]
	life         context.Context
	stop         context.CancelFunc
	mu           sync.Mutex
	busy, closed bool
	buildPending bool
	problem      string
	work         sync.WaitGroup
	once         sync.Once
	closeErr     error
}

// New borrows the library's SQLite pools. The Store closes them after all
// index and model operations have stopped.
func New(reader, writer *sql.DB, modelDir string) *Service {
	model, modelErr := findModel(modelDir)
	var problem string
	if modelErr != nil {
		// A broken optional export must not prevent browsing the Markdown index.
		model = &localModel{}
		problem = modelErr.Error()
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{reader: reader, writer: writer, model: model, life: ctx, stop: cancel, problem: problem}
}

// Operations admitted before Close observe service cancellation. WaitGroup
// admission and the closed flag are protected by the same lock.
func (s *Service) operation(ctx context.Context) (context.Context, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, nil, sql.ErrConnDone
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	s.work.Add(1)
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.life, cancel)
	return ctx, func() { stop(); cancel(); s.work.Done() }, nil
}

func (s *Service) Status(ctx context.Context) (Status, error) {
	ctx, done, err := s.operation(ctx)
	if err != nil {
		return Status{}, err
	}
	defer done()
	s.mu.Lock()
	status := Status{Enabled: s.model.key != "", Busy: s.busy, Error: s.problem}
	s.mu.Unlock()
	coverage, err := dbsql.New(s.reader).VectorCoverage(ctx, s.model.key)
	status.Total, status.Indexed = int(coverage.Total), int(coverage.IndexedCount)
	return status, err
}

func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return sql.ErrConnDone
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.model.key == "" {
		return ErrUnavailable
	}
	if s.busy {
		// The current scan may have reached its final missing-vector check.
		s.buildPending = true
		return nil
	}
	s.busy = true
	s.problem = ""
	s.work.Add(1)
	go s.runBuild()
	return nil
}

func (s *Service) runBuild() {
	defer s.work.Done()
	for {
		err := s.build(s.life)
		s.mu.Lock()
		if s.buildPending && s.life.Err() == nil {
			s.buildPending = false
			s.mu.Unlock()
			continue
		}
		s.busy = false
		if err != nil && !errors.Is(err, context.Canceled) {
			s.problem = err.Error()
		}
		s.mu.Unlock()
		return
	}
}

func (s *Service) build(ctx context.Context) error {
	after := ""
	for {
		batch, err := dbsql.New(s.reader).MissingVectors(ctx, dbsql.MissingVectorsParams{MaxRunes: inputRunes, AfterHash: after, ModelKey: s.model.key})
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			if after != "" {
				after = ""
				continue
			} // Include any edits behind the cursor.
			return dbsql.New(s.writer).PruneVectors(ctx, s.model.key)
		}
		texts := make([]string, len(batch))
		for i, c := range batch {
			texts[i] = c.Body
		}
		vectors, err := s.model.embed(ctx, s.life, texts)
		if err != nil {
			return err
		}
		if err := s.write(ctx, batch, vectors); err != nil {
			return err
		}
		after = batch[len(batch)-1].ContentHash
	}
}

func (s *Service) write(ctx context.Context, batch []dbsql.MissingVectorsRow, vectors [][]float32) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := dbsql.New(tx)
	for i, c := range batch {
		vector := make([]byte, 4*len(vectors[i]))
		for j, x := range vectors[i] {
			binary.LittleEndian.PutUint32(vector[j*4:], math.Float32bits(x))
		}
		// A sync can edit or remove the input during inference. Check its
		// current content hash inside the same write that saves the vector.
		err = q.SaveLiveVector(ctx, dbsql.SaveLiveVectorParams{
			ModelKey: s.model.key, ContentHash: c.ContentHash, Vector: vector,
		})
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Service) Close() error {
	s.once.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.stop()
		s.mu.Unlock()
		s.work.Wait()
		s.closeErr = s.model.close()
	})
	return s.closeErr
}
