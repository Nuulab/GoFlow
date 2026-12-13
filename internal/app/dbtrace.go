package app

import (
	"context"
	"encoding/json"
	"time"

	"github.com/nuulab/goflow/pkg/trace"
)

type dbTrace struct{ app *App }

func (db dbTrace) OnStart(trace.SpanData) {}
func (db dbTrace) OnEnd(span trace.SpanData) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	b, err := json.Marshal(span)
	if err == nil {
		err = db.app.db.Bucket("trace").Save(ctx, span.TraceID+"/"+span.SpanID, b)
	}
	if err != nil {
		db.app.log.Printf("record trace: %v", err)
	}
}
func (db dbTrace) restore(store *trace.MemoryStore, max int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return db.app.db.Bucket("trace").Each(ctx, max, func(_ string, data []byte) error {
		var span trace.SpanData
		if err := json.Unmarshal(data, &span); err != nil {
			return err
		}
		store.OnEnd(span)
		return nil
	})
}
