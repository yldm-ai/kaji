package protocol

import "time"

const (
	MsgSessionSearchReq      = "session.search.request"
	MsgSessionSearchResp     = "session.search.response"
	MsgSessionFindByFileReq  = "session.find_by_file.request"
	MsgSessionFindByFileResp = "session.find_by_file.response"
	MsgSessionFilesReq       = "session.files.request"
	MsgSessionFilesResp      = "session.files.response"
)

// SearchSessionsRequest searches session titles, messages, tool calls and touched files with the query language in search_query.go. WorkspaceID scopes the search; query fields only narrow inside it.
type SearchSessionsRequest struct {
	Query       string `json:"query"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	Limit       int    `json:"limit,omitempty"`
	Offset      int    `json:"offset,omitempty"`
}

type ChatSearchMatch struct {
	SessionID    string `json:"sessionId"`
	SessionTitle string `json:"sessionTitle"`
	WorkspaceID  string `json:"workspaceId"`
	Provider     string `json:"provider"`
	Archived     bool   `json:"archived,omitempty"`
	Sequence     int64  `json:"sequence"`
	ItemType     string `json:"itemType"`
	// MatchKind is what matched: SearchKindTitle, SearchKindMessage, SearchKindTool or SearchKindFile; Path is the touched file of a file match.
	MatchKind string    `json:"matchKind"`
	Path      string    `json:"path,omitempty"`
	Snippet   string    `json:"snippet"`
	Timestamp time.Time `json:"timestamp"`
}

type SearchSessionsResponse struct {
	Query   string            `json:"query"`
	Matches []ChatSearchMatch `json:"matches"`
	// Warnings word the query tokens that were not used as written (SearchWarning.String).
	Warnings []string `json:"warnings,omitempty"`
	// HasMore reports more matches past Offset+len(Matches).
	HasMore bool `json:"hasMore,omitempty"`
}

// FindSessionsRequest asks which sessions touched files matching Path (an exact path, a directory or a glob), as git blame does for lines. Since and Until take the after:/before: forms (ISO dates, today, 3d).
type FindSessionsRequest struct {
	Path            string `json:"path"`
	Since           string `json:"since,omitempty"`
	Until           string `json:"until,omitempty"`
	Provider        string `json:"provider,omitempty"`
	IncludeArchived bool   `json:"includeArchived,omitempty"`
	WorkspaceID     string `json:"workspaceId,omitempty"`
	Limit           int    `json:"limit,omitempty"`
}

// Sources of a SessionFileTouch.
const (
	SessionFileSourceTool = "tool"
	SessionFileSourceDiff = "diff"
)

// SessionFileTouch is one session's latest recorded change to a file: from an edit or write tool call (SessionFileSourceTool) or from the diff of a finished turn (SessionFileSourceDiff). TurnSeq is the timeline row the change is recorded on.
type SessionFileTouch struct {
	SessionID    string    `json:"sessionId"`
	SessionTitle string    `json:"sessionTitle"`
	WorkspaceID  string    `json:"workspaceId"`
	Path         string    `json:"path"`
	TurnSeq      int64     `json:"turnSeq"`
	Timestamp    time.Time `json:"timestamp"`
	Source       string    `json:"source"`
}

// FindSessionsResponse lists the sessions that touched matching files, newest first.
type FindSessionsResponse struct {
	Path string             `json:"path"`
	Rows []SessionFileTouch `json:"rows"`
}

// SessionFilesRequest asks for the files a session wrote or edited.
type SessionFilesRequest struct {
	SessionID string `json:"sessionId"`
}

// SessionFile is a file a session wrote or edited. Path is relative to the session's folder for a file in it, and TurnSeq the timeline row its last change is recorded on. Deleted is only told of a file in the session's folder.
type SessionFile struct {
	Path      string    `json:"path"`
	Timestamp time.Time `json:"timestamp"`
	TurnSeq   int64     `json:"turnSeq"`
	Deleted   bool      `json:"deleted,omitempty"`
}

// SessionFilesResponse lists a session's files, the last changed first. Truncated means that there are older ones.
type SessionFilesResponse struct {
	Files     []SessionFile `json:"files"`
	Truncated bool          `json:"truncated,omitempty"`
}
