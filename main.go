// Command inotifywait-reloader watches files and directories and reloads a
// service when they change, either with an HTTP request or with SIGHUP.
package main

import (
	"os"

	"github.com/neticdk/inotifywait-reloader/cmd"
)

// version is set at build time.
var version = "HEAD"

func main() {
	os.Exit(cmd.Execute(version))
}
