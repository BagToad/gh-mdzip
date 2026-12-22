package main

import (
	"os"

	"github.com/BagToad/gh-mdzip/internal/app"
)

var version = "dev"

func main() {
	os.Exit(app.Run(version, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
