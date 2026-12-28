package protocol

// The plugin directory is a list in Kaji's own repository, packages/daemon/plugins/directory.yaml. What a plugin.directory request is about is a folder on the host, hence the other name here.
const (
	MsgPluginCatalogReq  = "plugin.catalog.request"
	MsgPluginCatalogResp = "plugin.catalog.response"
)

// PluginCatalog is the plugin directory. Daemons that have it advertise ServerFeatures.PluginCatalog.
type PluginCatalog struct {
	Entries []PluginCatalogEntry `json:"entries"`
	// Offline says that the newest list could not be read and this is the one that came with the daemon.
	Offline bool `json:"offline,omitempty"`
}

// PluginCatalogEntry is a plugin of the directory. Source, ID and Ref are what a PluginSourceInstallRequest takes to install it.
type PluginCatalogEntry struct {
	ID          string `json:"id" yaml:"id"`
	Name        string `json:"name" yaml:"name"`
	Description string `json:"description" yaml:"description"`
	Author      string `json:"author" yaml:"author"`
	Source      string `json:"source" yaml:"source"`
	// Ref is the commit that was reviewed. The plugins of Kaji's own repository have none.
	Ref string `json:"ref,omitempty" yaml:"ref,omitempty"`
	// Website is where its code can be read.
	Website string `json:"website" yaml:"-"`
}

// InstallRequest is the request that installs the plugin.
func (e PluginCatalogEntry) InstallRequest() PluginSourceInstallRequest {
	return PluginSourceInstallRequest{Source: e.Source, ID: e.ID, Ref: e.Ref}
}
