//go:build !darwin

package core

// Elsewhere ps and /proc answer fast enough.

func kernelPS(string, ...string) ([]string, bool)  { return nil, false }
func kernelPSOn(string, string) ([]string, bool)   { return nil, false }
func kernelPSTerminals(string) ([]string, bool)    { return nil, false }
func kernelEnv(int) ([]string, bool)               { return nil, false }
func kernelOpenFiles(int) ([]string, string, bool) { return nil, "", false }
