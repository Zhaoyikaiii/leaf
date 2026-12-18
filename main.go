package main

import (
	"errors"
	"log"
	"os"
	"wuwei.local/app/internal/wuwei"
)

func main() {
	if err := wuwei.Run(os.Args[1:]); err != nil {
		if code, ok := errors.AsType[wuwei.CLIFailure](err); ok {
			os.Exit(int(code))
		}
		log.Fatal(err)
	}
}
