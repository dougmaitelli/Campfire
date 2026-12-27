// Command generate writes the compiled built-in themes as JSON for the web build.
package main

import (
	"encoding/json"
	"log"
	"os"

	"campfire/internal/campfire/themes"
)

func main() {
	builtins, err := themes.CompileBuiltins()
	if err != nil {
		log.Fatal(err)
	}

	if err := json.NewEncoder(os.Stdout).Encode(builtins); err != nil {
		log.Fatal(err)
	}
}
