package main

import (
	"log"
	"os"

	"github.com/nuulab/goflow/pkg/api"
)

func main() {
	doc, err := api.OpenAPI()
	if err != nil {
		log.Fatal(err)
	}
	if err = os.WriteFile("sdk/openapi.json", append(doc, '\n'), 0644); err != nil {
		log.Fatal(err)
	}
}
