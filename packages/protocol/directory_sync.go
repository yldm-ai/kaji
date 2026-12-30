package protocol

const (
	MsgDirSyncReq          = "directory.sync.request"
	MsgDirSyncResp         = "directory.sync.response"
	MsgDirSyncManifestReq  = "directory.sync.manifest.request"
	MsgDirSyncManifestResp = "directory.sync.manifest.response"
	MsgDirSyncReadReq      = "directory.sync.read.request"
	MsgDirSyncReadResp     = "directory.sync.read.response"
	MsgDirSyncApplyReq     = "directory.sync.apply.request"
	MsgDirSyncApplyResp    = "directory.sync.apply.response"
)

type DirectorySyncRequest struct {
	SourceDir    string   `json:"sourceDir"`
	TargetDir    string   `json:"targetDir"`
	TargetHostID string   `json:"targetHostId,omitempty"` // optional ConnectedHost ID for remote WS sync
	Direction    string   `json:"direction,omitempty"`    // "push" (default) | "pull"
	Include      []string `json:"include,omitempty"`      // has never narrowed a sync, so the daemon refuses a request that has it
	Exclude      []string `json:"exclude,omitempty"`
	DeleteExtra  bool     `json:"deleteExtra,omitempty"`
	DryRun       bool     `json:"dryRun,omitempty"`
}

type DirectorySyncResult struct {
	Copied   []string `json:"copied,omitempty"`
	Updated  []string `json:"updated,omitempty"`
	Deleted  []string `json:"deleted,omitempty"`
	Skipped  int      `json:"skipped,omitempty"`
	Bytes    int64    `json:"bytes,omitempty"`
	DryRun   bool     `json:"dryRun,omitempty"`
	Remote   bool     `json:"remote,omitempty"`
	HostName string   `json:"hostName,omitempty"`
	// LeftOut names the source's files that the target has no place for: at or behind a link or special file, or beside a file whose name its disk does not tell from theirs.
	LeftOut []string `json:"leftOut,omitempty"`
	// TargetReadError is the first part of the target that could not be read, whose extra files are neither named nor deleted.
	TargetReadError string `json:"targetReadError,omitempty"`
}

type DirSyncFileMeta struct {
	RelPath string `json:"relPath"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
	Mode    uint32 `json:"mode"`
	ModTime int64  `json:"modTime"`
}

type DirSyncManifestRequest struct {
	Dir     string   `json:"dir"`
	Exclude []string `json:"exclude,omitempty"`
}

type DirSyncManifestResponse struct {
	Files []DirSyncFileMeta `json:"files,omitempty"`
	// Found tells an empty directory from one that does not exist. Older daemons never set it.
	Found bool `json:"found,omitempty"`
	// LeftOut names the links, special files, excluded entries and files of the host's own Kaji database that are not in Files.
	LeftOut []string `json:"leftOut,omitempty"`
	// FoldsCase tells that the disk takes names that differ only in case for the same file.
	FoldsCase bool `json:"foldsCase,omitempty"`
	// FoldsForm tells that the disk takes the composed and the decomposed spelling of an accented letter for the same name.
	FoldsForm bool `json:"foldsForm,omitempty"`
	// ReadError is the first part of the directory that could not be read, so Files is incomplete.
	ReadError string `json:"readError,omitempty"`
}

type DirSyncReadRequest struct {
	Dir   string   `json:"dir"`
	Paths []string `json:"paths"`
}

type DirSyncFilePayload struct {
	RelPath       string `json:"relPath"`
	Mode          uint32 `json:"mode"`
	ContentBase64 string `json:"contentBase64"`
}

type DirSyncReadResponse struct {
	Files []DirSyncFilePayload `json:"files,omitempty"`
}

type DirSyncApplyRequest struct {
	Dir         string               `json:"dir"`
	Files       []DirSyncFilePayload `json:"files,omitempty"`
	DeletePaths []string             `json:"deletePaths,omitempty"`
	// DryRun only checks whether the changes can be made; the files need no content then. Older daemons check the paths alone.
	DryRun bool `json:"dryRun,omitempty"`
}

type DirSyncApplyResponse struct {
	Written int   `json:"written"`
	Deleted int   `json:"deleted"`
	Bytes   int64 `json:"bytes"`
}
