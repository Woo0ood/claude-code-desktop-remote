// Package pagejs renders embedded Electron scripts with JSON arguments.
package pagejs

import (
	"embed"
	"encoding/json"
	"fmt"
	"strings"
)

//go:embed js/*.js
var scripts embed.FS

// Render wraps the named script body in an immediately invoked function.
// Script bodies receive their JSON arguments through JavaScript's arguments object.
func Render(name string, args ...any) (string, error) {
	script, err := scripts.ReadFile("js/" + name + ".js")
	if err != nil {
		return "", fmt.Errorf("page script %q: %w", name, err)
	}
	return render(string(script), args...)
}

func render(script string, args ...any) (string, error) {
	encoded := make([]string, 0, len(args))
	for i, arg := range args {
		data, err := json.Marshal(arg)
		if err != nil {
			return "", fmt.Errorf("encode page script argument %d: %w", i+1, err)
		}
		// Marshal escapes HTML characters. Escape dollars as well so an argument
		// cannot introduce an interpolation marker into the enclosing template.
		encoded = append(encoded, strings.ReplaceAll(string(data), "$", `\u0024`))
	}
	return "(function(){\n" + script + "\n})(" + strings.Join(encoded, ",") + ")", nil
}
