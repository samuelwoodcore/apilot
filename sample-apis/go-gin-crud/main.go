package main

import (
	"log"

	"sample-apis/go-gin-crud/internal/httpapi"
)

func main() {
	r := httpapi.NewRouter()
	if err := r.Run(":5000"); err != nil {
		log.Fatal(err)
	}
}
