//go:build (!linux || android) && !js

package agentworker

func cgroupOf(int) cgroup { return "" }

func ownCgroup() cgroup { return "" }

func ownSlice(int, string) error { return nil }

func capCPU(int) error { return nil }

func capMemory(int) error { return nil }

func endFirst(int) error { return nil }

func workerEnv() []string { return nil }
