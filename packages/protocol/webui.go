package protocol

// WebUIConfig is the web_ui section of config.yaml.
type WebUIConfig struct {
	// Enabled fetches the web app of the daemon's release and serves it at the daemon's address, under the daemon's access rules.
	Enabled bool `yaml:"enabled,omitempty"`
}

// The states of a daemon's web app.
const (
	WebUIReady    = "ready"
	WebUIFetching = "fetching"
	// WebUIMissing means that no release has a web app that fits the daemon yet.
	WebUIMissing = "missing"
	WebUIFailed  = "failed"
)

// WebUIStatus is what daemon.status says about the web app. State is "" while it is off.
type WebUIStatus struct {
	State string `json:"state"`
	// Version is that of the web app, which can be older than the daemon.
	Version string `json:"version,omitempty"`
	// Error is why the web app of this version is not there. An older one can be ready all the same.
	Error string `json:"error,omitempty"`
}
