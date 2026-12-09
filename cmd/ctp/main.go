// Command ctp is the Claude teleprompter.
package main

import (
	"os"

	"github.com/Szmelc-INC/Szajs-4-Claude/internal/cli"
)

func main() { os.Exit(cli.Execute()) }
