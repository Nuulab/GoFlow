package runner

import (
	"context"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/nuulab/goflow/pkg/factory/blob"
)

// BlobEvidence stores evidence in a pkg/factory/blob store (S3-compatible or
// file system) under <Prefix>runs/<sandbox>/out/<name>, write-once.
type BlobEvidence struct {
	Store  blob.Store
	Prefix string
}

// Put implements EvidenceStore.
func (b BlobEvidence) Put(ctx context.Context, jobID, name string, r io.Reader, size int64) error {
	clean := strings.TrimPrefix(path.Clean("/"+name), "/")
	key := b.Prefix + "runs/" + SandboxName(jobID) + "/out/" + clean
	if !blob.ValidKey(key) {
		return fmt.Errorf("evidence: %q is not a valid object key", key)
	}
	_, err := b.Store.Put(ctx, key, io.LimitReader(r, size), &blob.PutOptions{IfNotExists: true})
	return err
}
