package main

import (
	"os"

	"piwinshrink/internal/cli"
)

func main() {
	os.Exit(cli.Execute(os.Args[1:]))
}
