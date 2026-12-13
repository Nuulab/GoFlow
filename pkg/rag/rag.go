// Package rag indexes text documents and returns ranked chunks with source offsets.
package rag

import (
	"context"
	"errors"
	"maps"
	"sort"
	"sync"

	"github.com/nuulab/goflow/pkg/ai"
	"github.com/nuulab/goflow/pkg/core"
)

type Document struct {
	ID, Text string
	Metadata map[string]string
}

// Hit uses zero-based rune offsets, End exclusive.
type Hit struct {
	Document
	Start, End int
	Score      float64
}
type chunk struct {
	hit    Hit
	vector []float32
}
type Index struct {
	Model core.Embedder
	mu    sync.RWMutex
	docs  map[string][]chunk
}
type Rerank func(context.Context, string, []Hit) ([]Hit, error)

func (i *Index) Ingest(ctx context.Context, doc Document, size, overlap int) error {
	if doc.ID == "" || doc.Text == "" || size <= 0 || overlap < 0 || overlap >= size || i.Model == nil {
		return errors.New("invalid document, model or chunk size")
	}
	runes := []rune(doc.Text)
	var chunks []chunk
	var texts []string
	for start := 0; start < len(runes); start += size - overlap {
		end := start + min(size, len(runes)-start)
		text := string(runes[start:end])
		chunks = append(chunks, chunk{hit: Hit{Document: Document{doc.ID, text, maps.Clone(doc.Metadata)}, Start: start, End: end}})
		texts = append(texts, text)
		if end == len(runes) {
			break
		}
	}
	vectors, err := i.Model.Embed(ctx, texts)
	if err != nil {
		return err
	}
	if len(vectors) != len(chunks) {
		return errors.New("embedding count mismatch")
	}
	for n, v := range vectors {
		if len(v) == 0 || len(v) != len(vectors[0]) {
			return errors.New("invalid embedding")
		}
		chunks[n].vector = v
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.docs == nil {
		i.docs = map[string][]chunk{}
	}
	i.docs[doc.ID] = chunks
	return nil
}
func (i *Index) Search(ctx context.Context, query string, filter map[string]string, k int, rerank Rerank) ([]Hit, error) {
	if i.Model == nil || k <= 0 {
		return nil, errors.New("model and positive result limit required")
	}
	v, err := i.Model.EmbedQuery(ctx, query)
	if err != nil {
		return nil, err
	}
	var hits []Hit
	i.mu.RLock()
	for _, doc := range i.docs {
	next:
		for _, c := range doc {
			for key, want := range filter {
				if got, ok := c.hit.Metadata[key]; !ok || got != want {
					continue next
				}
			}
			if len(v) != len(c.vector) {
				i.mu.RUnlock()
				return nil, errors.New("embedding dimension mismatch")
			}
			h := c.hit
			h.Metadata = maps.Clone(h.Metadata)
			h.Score = ai.CosineSimilarity(c.vector, v)
			hits = append(hits, h)
		}
	}
	i.mu.RUnlock()
	sort.Slice(hits, func(a, b int) bool {
		x, y := hits[a], hits[b]
		if x.Score != y.Score {
			return x.Score > y.Score
		}
		if x.ID != y.ID {
			return x.ID < y.ID
		}
		return x.Start < y.Start
	})
	if rerank != nil {
		hits, err = rerank(ctx, query, hits)
		if err != nil {
			return nil, err
		}
	}
	return hits[:min(k, len(hits))], nil
}
