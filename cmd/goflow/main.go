// GoFlow CLI - Main entry point
package main

import (
	"os"

	"github.com/nuulab/goflow/cmd/goflow/cmd"
)

func main() {
	if err := cmd.Execute(); err != nil {
		os.Exit(1)
	}
}
