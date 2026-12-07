package main

import (
	"os"

	"vibeq/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:]))
}
