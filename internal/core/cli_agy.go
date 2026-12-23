package core

// The module of Antigravity's CLI: its identity only.

func newAgy() *cliModule {
	return &cliModule{
		name:    "agy",
		label:   "Antigravity CLI",
		program: "agy",
		// The names are in its binary. That it sets them for the commands it
		// runs is not proven.
		sessionVars:  []string{"ANTIGRAVITY_CONVERSATION_ID"},
		markVars:     []string{"ANTIGRAVITY_AGENT"},
		identityOnly: true,
	}
}
