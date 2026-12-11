// Package semantic builds an optional, offline content-addressed index of
// note chunks. Only an explicit Start call schedules background inference.
package semantic

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"math"
	"net/url"
	"path/filepath"
	"sync"

	_ "modernc.org/sqlite"
)

var (
	ErrUnavailable = errors.New("未找到可用的本地 BGE 模型")
	ErrNotReady    = errors.New("尚未建立可用的向量索引")
)

type Status struct {
	Enabled bool   `json:"enabled"`
	Indexed int    `json:"indexed"`
	Total   int    `json:"total"`
	Busy    bool   `json:"busy"`
	Error   string `json:"error,omitempty"`
}
type Hit struct {
	Path    string  `json:"path"`
	Title   string  `json:"title"`
	Snippet string  `json:"snippet"`
	Score   float64 `json:"score"`
}

type Service struct {
	db           *sql.DB
	model        *localModel
	life         context.Context
	stop         context.CancelFunc
	mu           sync.Mutex
	busy, closed bool
	problem      string
	work         sync.WaitGroup
	once         sync.Once
	closeErr     error
}

func New(dbPath, modelDir string) (*Service, error) {
	model, modelErr := findModel(modelDir)
	var problem string
	if modelErr != nil {
		// A broken optional export must not prevent browsing the Markdown index.
		model = &localModel{}
		problem = modelErr.Error()
	}
	absolute, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, err
	}
	u := url.URL{Path: filepath.ToSlash(absolute)}
	db, err := sql.Open("sqlite", "file:"+u.EscapedPath()+"?_pragma=busy_timeout%285000%29")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	// index.Open owns the Ent migration for all entities, including vectors.
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{db: db, model: model, life: ctx, stop: cancel, problem: problem}, nil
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
	err = s.db.QueryRowContext(ctx, `SELECT count(*),count(v.content_hash)
		FROM chunks c LEFT JOIN semantic_vectors v ON v.model_key=? AND v.content_hash=c.content_hash`, s.model.key).Scan(&status.Total, &status.Indexed)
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
		return nil
	}
	s.busy = true
	s.problem = ""
	s.work.Add(1)
	go func() {
		defer s.work.Done()
		err := s.build(s.life)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.busy = false
		if err != nil && !errors.Is(err, context.Canceled) {
			s.problem = err.Error()
		}
	}()
	return nil
}

type pendingChunk struct{ hash, text string }

func (s *Service) missing(ctx context.Context, after string) ([]pendingChunk, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.content_hash,substr(c.content,1,?)
		FROM chunks c WHERE c.content_hash>? AND NOT EXISTS
		(SELECT 1 FROM semantic_vectors v WHERE v.model_key=? AND v.content_hash=c.content_hash)
		GROUP BY c.content_hash ORDER BY c.content_hash LIMIT 4`, inputRunes, after, s.model.key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var batch []pendingChunk
	for rows.Next() {
		var c pendingChunk
		if err := rows.Scan(&c.hash, &c.text); err != nil {
			return nil, err
		}
		batch = append(batch, c)
	}
	return batch, rows.Err()
}

func (s *Service) build(ctx context.Context) error {
	after := ""
	for {
		batch, err := s.missing(ctx, after)
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			if after != "" {
				after = ""
				continue
			} // Include any edits behind the cursor.
			_, err = s.db.ExecContext(ctx, `DELETE FROM semantic_vectors WHERE model_key=?
				AND NOT EXISTS (SELECT 1 FROM chunks WHERE content_hash=semantic_vectors.content_hash)`, s.model.key)
			return err
		}
		texts := make([]string, len(batch))
		for i, c := range batch {
			texts[i] = c.text
		}
		vectors, err := s.model.embed(ctx, s.life, texts)
		if err != nil {
			return err
		}
		if err := s.write(ctx, batch, vectors); err != nil {
			return err
		}
		after = batch[len(batch)-1].hash
	}
}

func (s *Service) write(ctx context.Context, batch []pendingChunk, vectors [][]float32) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, c := range batch {
		vector := make([]byte, 4*len(vectors[i]))
		for j, x := range vectors[i] {
			binary.LittleEndian.PutUint32(vector[j*4:], math.Float32bits(x))
		}
		// A sync can edit or remove the input during inference. Check its
		// current content hash inside the same write that saves the vector.
		_, err = tx.ExecContext(ctx, `INSERT INTO semantic_vectors(model_key,content_hash,vector)
			SELECT ?,?,? WHERE EXISTS(SELECT 1 FROM chunks WHERE content_hash=?)
			ON CONFLICT(model_key,content_hash) DO NOTHING`, s.model.key, c.hash, vector, c.hash)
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
		s.closeErr = errors.Join(s.model.close(), s.db.Close())
	})
	return s.closeErr
}
