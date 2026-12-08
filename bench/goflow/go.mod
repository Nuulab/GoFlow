module github.com/nuulab/goflow/bench/goflow

go 1.26.0

require github.com/nuulab/goflow v0.0.0

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/dgryski/go-rendezvous v0.0.0-20200823014737-9f7001d12a5f // indirect
	github.com/redis/go-redis/v9 v9.17.2 // indirect
)

// Benchmark the working tree of this repository, not a published release.
replace github.com/nuulab/goflow => ../..
