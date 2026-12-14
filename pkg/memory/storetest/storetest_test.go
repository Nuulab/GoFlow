package storetest_test

import (
	"testing"

	"github.com/nuulab/goflow/pkg/memory"
	"github.com/nuulab/goflow/pkg/memory/storetest"
)

func TestStoretestConformanceWithMemoryStore(t *testing.T) {
	storetest.Run(t, func(t *testing.T) memory.Store {
		t.Helper()
		return memory.NewInMemoryStore()
	})
}
