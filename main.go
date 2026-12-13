package main

import (
	"errors"
	"leaf.local/app/internal/leaf"
	"log"
	"os"
)

func main() {
	if err := leaf.Run(os.Args[1:]); err != nil {
		if code, ok := errors.AsType[leaf.CLIFailure](err); ok {
			os.Exit(int(code))
		}
		log.Fatal(err)
	}
}
