package main

import (
	"os"

	"compound/internal/agentloop"
)

var version = "0.0.0-dev"

func main() {
	os.Exit(agentloop.CLI(os.Args[1:], version, os.Stdin, os.Stdout, os.Stderr))
}
