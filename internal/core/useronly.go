package core

// UserOnly refuses a command run from an agent session (§20.7), as Caller
// tells it.
func UserOnly(what string) error {
	if Caller().Agent {
		return fail(ExitUsage, "user_only", "%s is for the user: run it yourself in a terminal, not from an agent's session", what)
	}
	return nil
}
