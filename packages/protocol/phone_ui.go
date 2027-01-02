package protocol

const (
	// MsgPhoneUIReq asks for the phone's user interface that the daemon hands out (PhoneUI). Daemons that answer it advertise ServerFeatures.PhoneUI.
	MsgPhoneUIReq  = "phone_ui.get.request"
	MsgPhoneUIResp = "phone_ui.get.response"
	// MsgPhoneUIReadReq reads a part of one of its files (PhoneUIReadRequest, answered by PhoneUIReadResponse).
	MsgPhoneUIReadReq  = "phone_ui.read.request"
	MsgPhoneUIReadResp = "phone_ui.read.response"
	// MsgPhoneUIChanged pushes the PhoneUI when another one was published or it was withdrawn.
	MsgPhoneUIChanged = "phone_ui.changed"
)

const (
	// PhoneUIContract is what the page and the app around it expect of each other: the address of the socket, the messages of the page and what the app injects. An app shows no page with a higher number than its own.
	PhoneUIContract = 1
	// PhoneUIChunkBytes is how much of a file one PhoneUIReadResponse carries at most.
	PhoneUIChunkBytes = 1 << 20
	// MaxPhoneUIBytes bounds all files of one user interface together.
	MaxPhoneUIBytes = 256 << 20
)

// What a computer has its phones do with the user interface that it hands out.
const (
	// PhoneUIOn has phones offer it by themselves, and `kaji rollout` publish that of each release.
	PhoneUIOn = "on"
	// PhoneUIOff has phones show the one they were installed with, whatever is published.
	PhoneUIOff = "off"
)

// PhoneUI is a build of the phone's app for the web, which the phone downloads from its computer and shows in place of the one it was installed with. Without a Revision the daemon has none.
type PhoneUI struct {
	// Revision is a hash over the names and the contents of Files.
	Revision string        `json:"revision,omitempty"`
	Version  string        `json:"version,omitempty"`
	Contract int           `json:"contract,omitempty"`
	Files    []PhoneUIFile `json:"files,omitempty"`
	// On says that this computer wants its phones to show it (PhoneUIOn), so they offer it by themselves.
	On bool `json:"on,omitempty"`
}

// PhoneUIFile is one file, with a relative path that has forward slashes.
type PhoneUIFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type PhoneUIReadRequest struct {
	SHA256 string `json:"sha256"`
	Offset int64  `json:"offset,omitempty"`
}

type PhoneUIReadResponse struct {
	Data []byte `json:"data,omitempty"`
}
