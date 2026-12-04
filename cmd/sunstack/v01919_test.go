package main

import "testing"

// A launcher records the model its command runs, or the models it takes
// with --model; hire and rename refuse an agent name that repeats a
// launcher or model, since one agent runs on any of them.
func TestLaunchModelsAndAgentNames(t *testing.T) {
	env := isolatedEnv(t)
	p := fixture(t)
	r := sh(t, p, env, "launch", "set", "kimi", "--tool", "claude", "--cmd", "cc-mux kimi-k3.1-pro --", "--model", "kimi-k3.1-pro")
	expect(t, r, 0, "set a fixed model")
	requireContains(t, r.out, "runs kimi-k3.1-pro itself")
	expect(t, sh(t, p, env, "launch", "set", "acct2", "--tool", "claude", "--cmd", "cswap run 2 --", "--models", "opus, sonnet"), 0, "set models")
	expect(t, sh(t, p, env, "launch", "set", "x", "--tool", "claude", "--model", "a", "--models", "b"), 2, "model and models together")
	r = sh(t, p, env, "launch")
	expect(t, r, 0, "list")
	requireContains(t, r.out, "acct2 (claude): cswap run 2 --; models opus, sonnet (passed as --model)", "kimi (claude): cc-mux kimi-k3.1-pro --; runs kimi-k3.1-pro itself")

	r = sh(t, p, env, "hire", "builder", "opus")
	expect(t, r, 2, "hire a model name")
	requireContains(t, r.out+r.stderr, "launcher_name")
	expect(t, sh(t, p, env, "hire", "builder", "kimi"), 2, "hire a launcher name")
	expect(t, sh(t, p, env, "hire", "builder", "core"), 0, "hire a work name")
	expect(t, sh(t, p, env, "rename", "builder.core", "builder.sonnet"), 2, "rename to a model name")
}
