package main

import (
	"os"

	tieshou "github.com/pandarick916/unic-plugin-tieshou"
	"github.com/uniclipboard/unic/plugin"
)

func main() {
	if err := plugin.Serve(tieshou.New()); err != nil {
		os.Exit(1)
	}
}
