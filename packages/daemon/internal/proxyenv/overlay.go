//go:build !js

package proxyenv

import (
	"maps"
	"os"
)

// overlay is a set of variables put over the environment the process started with.
type overlay struct {
	applied map[string]string
	// inherited holds what the variables were before the overlay; a nil value was not set.
	inherited map[string]*string
}

// set puts env over the environment in place of what the overlay had, and reports whether anything changed. Nothing is left of it with a nil env.
func (o *overlay) set(env map[string]string) bool {
	if maps.Equal(env, o.applied) {
		return false
	}
	for name, was := range o.inherited {
		if _, stays := env[name]; stays {
			continue
		}
		if was == nil {
			_ = os.Unsetenv(name)
		} else {
			_ = os.Setenv(name, *was)
		}
		delete(o.inherited, name)
	}
	if o.inherited == nil {
		o.inherited = make(map[string]*string, len(env))
	}
	for name, value := range env {
		if _, known := o.inherited[name]; !known {
			o.inherited[name] = nil
			if was, ok := os.LookupEnv(name); ok {
				o.inherited[name] = &was
			}
		}
		_ = os.Setenv(name, value)
	}
	o.applied = env
	return true
}

// before is what the variable was without the overlay.
func (o *overlay) before(name string) string {
	if was, ok := o.inherited[name]; ok {
		if was == nil {
			return ""
		}
		return *was
	}
	return os.Getenv(name)
}
