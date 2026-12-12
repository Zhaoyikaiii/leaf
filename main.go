package main

import (
	"errors"
	"log"
	"os"

	"leaf.local/app/internal/leaf"
)

func main() {
	if err := leaf.Run(os.Args[1:]); err != nil {
		if failure, ok := errors.AsType[leaf.CLIFailure](err); ok {
			os.Exit(int(failure))
		}
		log.Fatal(err)
	}
}
