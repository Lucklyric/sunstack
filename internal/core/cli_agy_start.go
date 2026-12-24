package core

import "time"

// agyAccess: agy has no read-only mode that holds: its plan mode can be left
// from its own menu. full-auto accepts edits.
var agyAccess = map[string]string{"full-auto": " --mode accept-edits"}

func agyModelFlags(model, effort string) string {
	out := ""
	if model != "" {
		out += " --model '" + model + "'"
	}
	if effort != "" {
		out += " --effort " + effort
	}
	return out
}

func agyReadFile(path string) string {
	return "Read the file " + path + " and follow the instructions in it."
}

// renameAgy gives a new session its title with agy's own command. That is
// also what makes its conversation, before the first prompt.
func renameAgy(socket, pane, title string) {
	renameStarted(socket, pane, agyCLI.name, title, 10*time.Second)
}
