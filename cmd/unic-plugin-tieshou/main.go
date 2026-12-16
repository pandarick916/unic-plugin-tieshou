package main

import (
	"os"

	starter "github.com/pandarick916/unic-plugin-tieshou"
	"github.com/uniclipboard/unic/plugin"
)

func main() {
	if err := plugin.Serve(starter.New()); err != nil {
		os.Exit(1)
	}
}
