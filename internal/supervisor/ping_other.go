//go:build !windows && !linux && !darwin

package supervisor

func runPingCommand(string) ([]byte, error) { return nil, nil }
