package protocol

import (
	"fmt"
	"time"
)

// Limits of DaemonConfig.AgentIdleMinutes.
const (
	DefaultAgentIdleMinutes = 10
	// MaxAgentIdleMinutes caps the time at one day.
	MaxAgentIdleMinutes = 1440
)

// AgentIdleRelease is AgentIdleMinutes as a duration; negative means that a quiet agent is not released.
func (c DaemonConfig) AgentIdleRelease() time.Duration {
	if c.AgentIdleMinutes == 0 {
		return -1
	}
	return time.Duration(c.AgentIdleMinutes) * time.Minute
}

// ValidateAgentIdleMinutes checks AgentIdleMinutes; 0 keeps quiet agents running.
func ValidateAgentIdleMinutes(minutes int) error {
	if minutes < 0 || minutes > MaxAgentIdleMinutes {
		return fmt.Errorf("agent idle minutes must be between 0 and %d, got %d", MaxAgentIdleMinutes, minutes)
	}
	return nil
}
